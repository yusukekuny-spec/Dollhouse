package saya

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// Prompt prefix caching, counted honestly.
//
// Saya is a relay: the engines do their own prompt caching, and a
// conversation's beginning — its system prompt, the module's instructions,
// the tool definitions and the history — is read again by the engine only
// when it is not remembered. What Saya can see from outside is how often
// that beginning was already known, and how much of it that was; what time
// or memory the engine saved cannot be seen from here, and is not claimed.
//
// Every module's beginning is counted apart from every other module's and
// every other model's: one project's conversation never counts as a hit
// for another's. The counting lives only until Saya closes; the engines'
// own caches do the real work.

// maxPrefixes is how many different beginnings one module and model keep
// track of. Beyond that the oldest is forgotten, as the engines forget
// theirs.
const maxPrefixes = 32

// prefixFresh is how long after a reuse a beginning still counts as hot for
// scheduling: the engine is likelier to still remember it. See gate.go.
const prefixFresh = 5 * time.Minute

// prefixTrack is one module and model's remembered beginnings.
type prefixTrack struct {
	seen  map[string]bool
	order []string // insertion order, so the oldest goes first
}

// stablePrefix is the part of a conversation that stays the same from one
// request to the next: every message before the last question. It is nil
// when there is no history to remember, such as a first message or a
// request without any.
//
// Every message is kept whole, as it arrived, every field and all: a history
// that differs only in a tool call, a name or a tool_call_id is a different
// beginning the engine must read all over again, and must not be counted as
// the one before it. Whitespace inside a message that differs between two
// sendings is a conservative miss, never a false hit.
func stablePrefix(fields map[string]json.RawMessage) []byte {
	var msgs []json.RawMessage
	if json.Unmarshal(fields["messages"], &msgs) != nil || len(msgs) == 0 {
		return nil
	}
	last := -1
	for i, raw := range msgs {
		var m struct {
			Role string `json:"role"`
		}
		if json.Unmarshal(raw, &m) == nil && m.Role == "user" {
			last = i
		}
	}
	if last <= 0 {
		return nil // nothing before the question: no stable part
	}
	b, err := json.Marshal(msgs[:last])
	if err != nil {
		return nil
	}
	return b
}

// notePrefix counts one request's stable beginning for the module and model
// it went to. A beginning that was seen before is a hit; a new one is a
// miss the engine must read all over again.
func (e *Engine) notePrefix(who, id string, stable []byte) {
	if len(stable) == 0 || who == "" {
		return
	}
	sum := sha256.Sum256(stable)
	key := hex.EncodeToString(sum[:])
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.prefixes[who+"\x00"+id]
	if t == nil {
		t = &prefixTrack{seen: map[string]bool{}}
		e.prefixes[who+"\x00"+id] = t
	}
	hit := t.seen[key]
	if !hit {
		t.seen[key] = true
		t.order = append(t.order, key)
		for len(t.order) > maxPrefixes {
			delete(t.seen, t.order[0])
			t.order = t.order[1:]
		}
	}
	if l := e.links[who]; l != nil {
		if hit {
			l.PrefixHits++
			// The engine is likelier to still remember this beginning, so
			// the module goes before a cold one when turns are tied; see
			// gate.go. Engine lock first, then the gate's, as in the
			// snapshot.
			if r := e.running[id]; r != nil && r.gate != nil {
				r.gate.noteHot(who, time.Now())
			}
		} else {
			l.PrefixMisses++
		}
		l.PrefixBytes += int64(len(stable))
	}
}

// dropPrefixesLocked forgets every module's beginnings for one model, when the
// model goes: what its engine remembered went with it. The caller holds the lock.
func (e *Engine) dropPrefixesLocked(id string) {
	for k := range e.prefixes {
		if _, model, ok := strings.Cut(k, "\x00"); ok && model == id {
			delete(e.prefixes, k)
		}
	}
}
