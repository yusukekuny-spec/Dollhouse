package saya

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

// The kinds of request a module sends. Saya watches what each request asks
// for and remembers, per model and kind, whether guessing ahead pays: the
// engine decides how a model guesses, and Saya decides when and how far.
//
// The engines Saya pins expose three ways to guess ahead — the model's own
// next-token head (MTP), a small helper model (DFlash), and DMTP — plus, for
// packs, the pack's own drafting block. N-gram speculation, which would fit
// editing existing code best, is not exposed by the pinned engines, so
// editing takes a middling depth of the methods that are there rather than a
// promise that cannot be kept.
const (
	ClassChat       = "chat"
	ClassCode       = "code"
	ClassCreative   = "creative"
	ClassReasoning  = "reasoning"
	ClassEditing    = "editing"
	ClassStructured = "structured"
)

// classifyWorkload says what kind of request this is, from the request
// itself: the shape it asks the answer in, and the words of the question
// being asked. Only the last few messages are read, and only their words,
// so a huge conversation costs nothing more to sort than a small one. A
// wrong guess costs a little speed and nothing else.
func classifyWorkload(fields map[string]json.RawMessage) string {
	if wantsShape(fields) {
		return ClassStructured
	}
	text := lastWords(fields["messages"], 4)
	switch {
	case looksLikeEditing(text):
		return ClassEditing
	case looksLikeCode(text):
		return ClassCode
	case looksLikeCreative(text):
		return ClassCreative
	case looksLikeReasoning(text):
		return ClassReasoning
	}
	return ClassChat
}

// wantsShape is true when the request pins the shape of the answer: a JSON
// schema, a JSON object, or tools the model must call. Repetitive, strict
// output is where guessing ahead pays most.
func wantsShape(fields map[string]json.RawMessage) bool {
	for _, k := range []string{"tools", "functions"} {
		if raw, ok := fields[k]; ok {
			var list []json.RawMessage
			if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
				return true
			}
		}
	}
	if raw, ok := fields["response_format"]; ok {
		// Only a format that really asks for JSON counts; a request whose text
		// merely mentions JSON, or asks for plain text, does not.
		var rf struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &rf) == nil {
			return rf.Type == "json_object" || rf.Type == "json_schema"
		}
	}
	return false
}

var (
	editingRe   = regexp.MustCompile(`(?i)\b(edit|fix|refactor|rewrite|correct|patch|diff|typo)\b|^@@|^\+\+\s|^---\s`)
	codeRe      = regexp.MustCompile("(?i)```|\\b(func|def|class|import|return|const|compile|syntax|bug|error|traceback|stack|regex|script|code)\\b")
	creativeRe  = regexp.MustCompile(`(?i)\b(story|poem|song|character|fiction|novel|scene|dialogue|imagine|write me|draw|paint|lyrics|script for)\b`)
	reasoningRe = regexp.MustCompile(`(?i)\b(prove|derive|step by step|reason|why|how many|calculate|solve|logic|puzzle|compare|analyze|analyse)\b`)
)

func looksLikeEditing(s string) bool   { return editingRe.MatchString(s) }
func looksLikeCode(s string) bool      { return codeRe.MatchString(s) }
func looksLikeCreative(s string) bool  { return creativeRe.MatchString(s) }
func looksLikeReasoning(s string) bool { return reasoningRe.MatchString(s) }

// lastWords gathers the text of the n most recent messages, capped, so that
// classification stays cheap on long conversations. Message content is a
// string in the plain case and a list of parts in the multimodal one; only
// its words matter here.
func lastWords(raw json.RawMessage, n int) string {
	if len(raw) == 0 {
		return ""
	}
	// Only the last n messages are decoded; the others are only checked to
	// be messages, so a long conversation is not copied to read its end.
	all := elements(raw)
	if all == nil {
		return ""
	}
	type message struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	msgs := make([]message, 0, n)
	for i, m := range all {
		if i < len(all)-n {
			if json.Unmarshal(m, &struct {
				Role string `json:"role"`
			}{}) != nil {
				return ""
			}
			continue
		}
		var one message
		if json.Unmarshal(m, &one) != nil {
			return ""
		}
		msgs = append(msgs, one)
	}
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(messageText(m.Content))
		b.WriteByte('\n')
		if b.Len() > 16<<10 {
			break
		}
	}
	return b.String()
}

func messageText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
			b.WriteByte('\n')
		}
		return b.String()
	}
	return ""
}

// SpecChoice is what Saya learned about one model for one kind of request:
// whether guessing ahead pays, and how far to guess. Zero values mean
// "nothing learned yet": the class default stands.
type SpecChoice struct {
	Draft   string    `json:"draft,omitempty"`   // "" until learned, "off" when it does not pay, or the method
	DraftN  int       `json:"draft_n,omitempty"` // words guessed ahead
	Accept  float64   `json:"accept,omitempty"`  // share of guesses accepted, 0 when the engine does not say
	Samples int       `json:"samples,omitempty"` // answers the share was measured from
	At      time.Time `json:"at"`
}

// specKey names what was learned about one model for one kind of request.
// The model is the one the request asked for, so that a family shares what
// its files learned, whatever file answered.
func specKey(model, class string) string { return model + "|" + class }

const (
	specSamples  = 6    // answers before a learned share counts for a decision
	specPoor     = 0.25 // under this share, guessing ahead costs more than it gains
	specGood     = 0.6  // over this share, guessing further may pay
	specMaxDraft = 16   // never guess further than the engines accept
	specLearnMin = 8    // guesses in one answer before the share means anything
)

// specDepth is how far ahead each kind of request guesses by default, before
// anything was learned: programming and strict output are repetitive and
// guesses land often, so they guess far; creative writing varies word by
// word, so it guesses little.
func specDepth(class string) int {
	switch class {
	case ClassCode, ClassStructured:
		return 8
	case ClassCreative:
		return 2
	case ClassEditing:
		// N-gram speculation would fit editing best; the pinned engines do
		// not expose it, so editing takes a middling depth.
		return 4
	case ClassReasoning:
		return 4
	}
	return 4 // chat and anything unknown
}

// specMethod is the way this file can guess ahead, or "" when it cannot or
// the choice belongs to the pack itself.
func specMethod(m library.Model) string {
	if m.Pack {
		// Packs of the Qwen 4 family take a drafter by name; other packs
		// guess ahead with their own block, and how far is all Saya sets.
		if m.Info.Arch == "qwen4exp" {
			return "dflash2"
		}
		return ""
	}
	if m.Info.MTP {
		return "mtp"
	}
	if m.Draft != "" {
		return "dflash2"
	}
	return ""
}

// applySpec sets the recipe for the kind of request that is coming. It only
// changes guessing ahead: conversation length, slots and the rest stay as
// they were. A file that cannot guess ahead keeps its recipe untouched, and
// a choice that was measured — by tuning, or by what the requests themselves
// showed — is never overridden by a default.
func applySpec(r *llama.Recipe, m library.Model, class string, c SpecChoice) {
	if c.Draft == "off" {
		// Learned: for this kind of request, guessing ahead costs more than
		// it gains. It stays off; a later good share does not turn it back
		// on by itself, because flickering between guessing and not is
		// worse than guessing a little too little.
		r.Draft, r.DraftN = "off", 0
		return
	}
	if r.Draft == "off" {
		return // tuning measured that guessing does not pay, or deployment chose it
	}
	method := r.Draft // a method the recipe already chose stands
	switch method {
	case "":
		method = specMethod(m) // nothing decided: the file's own way to guess
	case llama.DraftOwn:
		method = "" // tuning kept the engine's own way and refused every helper
	}
	if method == "" {
		if m.Pack && c.DraftN > 0 {
			// A pack that guesses its own way still takes how far to guess.
			r.DraftN = min(c.DraftN, specMaxDraft)
		}
		return // nothing to guess with here; nothing is forced on
	}
	r.Draft = method
	switch {
	case c.DraftN > 0:
		r.DraftN = min(c.DraftN, specMaxDraft) // what the requests themselves showed
	case r.DraftN == 0:
		r.DraftN = specDepth(class) // nothing measured yet: the kind's starting point
	}
	// A depth already in the recipe was measured; it stands.
}

// specOn adjusts a recipe for the kind of request that is coming, from what
// was learned about this model. It is called while a model loads, so the
// learning of the moment counts and a model already answering is never
// disturbed.
func (e *Engine) specOn(r *llama.Recipe, m library.Model, id, class string) {
	if class == "" {
		return
	}
	e.mu.Lock()
	c := e.state.Spec[specKey(id, class)]
	e.mu.Unlock()
	applySpec(r, m, class, c)
}

// rememberSpec folds one answer's acceptance into what was learned about
// this model for this kind of request, and keeps it. The engine says how
// many guesses were made and accepted only when it says at all; when it
// does not, nothing is learned and the class default stands.
func (e *Engine) rememberSpec(id, class string, accept float64) {
	key := specKey(id, class)
	e.mu.Lock()
	if e.state.Spec == nil {
		e.state.Spec = map[string]SpecChoice{}
	}
	c := e.state.Spec[key]
	c.Samples++
	c.Accept = (c.Accept*float64(c.Samples-1) + accept) / float64(c.Samples)
	c.At = time.Now()
	if c.Draft == "" && c.DraftN == 0 {
		c.DraftN = specDepth(class)
	}
	specAdjust(&c, class)
	e.state.Spec[key] = c
	e.specDirty = true // written by housekeeping, not while the answer waits
	e.mu.Unlock()
}

// specSaveEvery is how often, at most, what the answers taught about guessing
// ahead is written to the disk. A write rewrites the whole state with two
// syncs, which no answer should wait for.
const specSaveEvery = 30 * time.Second

// saveSpec writes what the answers taught since the last write, once it is
// time, or at once with force, as when Saya closes. A write that fails is
// tried again the next time.
func (e *Engine) saveSpec(now time.Time, force bool) {
	e.mu.Lock()
	due := e.specDirty && (force || now.Sub(e.specSaved) >= specSaveEvery)
	if due {
		e.specDirty, e.specSaved = false, now
	}
	e.mu.Unlock()
	if due && e.persist() != nil {
		e.mu.Lock()
		e.specDirty = true
		e.mu.Unlock()
	}
}

// specAdjust turns the learned acceptance into a decision: poor acceptance
// disables guessing ahead for this kind, a middling share reduces how far it
// guesses, and a good share lets it guess as far as the class allows.
func specAdjust(c *SpecChoice, class string) {
	if c.Samples < specSamples || c.Draft == "off" {
		return // too few answers to learn from, or already given up on
	}
	switch {
	case c.Accept < specPoor:
		c.Draft = "off"
	case c.Accept < specGood:
		c.DraftN = max(c.DraftN/2, 1)
	default:
		c.DraftN = min(c.DraftN*2, specDepth(class))
	}
}

// holdClass is hold for a request of a known kind: the kind decides how the
// model guesses ahead when it is loaded. A model that is already loaded
// keeps the settings it was loaded with; the kind counts only for a new
// load, so a running model is never disturbed mid-answer.
func (e *Engine) holdClass(ctx context.Context, id, class string) (*running, error) {
	return e.holdWith(ctx, id, class)
}
