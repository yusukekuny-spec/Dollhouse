package saya

import (
	"os"
	"time"

	"dollhouse/engine/internal/monitor"
)

// What the user asks Saya to care about most. "auto", and the empty mode of
// files saved before modes existed, leave every choice to the goal.
var Modes = []string{"auto", "performance", "quality", "energy", "background", "long-context"}

// modePolicy is what a mode changes: the goal worked toward, how many
// conversations run at once, how long an idle model stays loaded, and
// whether a small card is treated as a big one so conversations do not
// shrink. Zero and false keep the user's own choice.
type modePolicy struct {
	goal  string // "" keeps the goal
	slots int    // 0 keeps the goal's; at most that many conversations at once
	sleep int    // idle minutes before a model is unloaded; 0 keeps the user's; negative never unloads
	long  bool   // treat a small card as a big one
}

// policyFor says what a mode changes. An unknown mode changes nothing: the
// user's own choices stand, as in auto.
func policyFor(mode string) modePolicy {
	switch mode {
	case "performance":
		return modePolicy{goal: "fast"}
	case "quality":
		// The best answers this computer can give: conversations stay as
		// long as the goal says even on a small card, which shrinks them
		// when memory is tight.
		return modePolicy{long: true}
	case "energy":
		return modePolicy{goal: "balanced", sleep: 5}
	case "background":
		// Work that runs on its own: one conversation at a time, and idle
		// models go soon so the computer stays responsive.
		return modePolicy{goal: "balanced", slots: 1, sleep: 2}
	case "long-context":
		return modePolicy{goal: "long"}
	}
	return modePolicy{}
}

// energy is what the cards drew and the models wrote while Saya ran. Both
// counts cover everything Saya did — the answers streamed to the chat, the
// measuring rounds of a tuning, the private questions, the answers a shape
// check dropped after asking again — so their ratio is tokens per joule over
// the whole run. An answer the shape check could not read whole is passed on
// without being counted, as it is passed on without being claimed for. The
// joules count only the cards' own draw, which is not the whole computer's.
type energy struct {
	joules float64
	tokens int64
	watts  float64   // the cards' draw at the last reading, 0 when no sensor answers
	at     time.Time // of the last reading
}

// energyView is what the GUI shows about energy. GPUOnly says what the
// numbers cover: the cards' own draw, not the whole computer's.
type energyView struct {
	Joules   float64 `json:"joules"`                     // what the cards drew since Saya started
	Tokens   int64   `json:"tokens"`                     // words written since Saya started
	Watts    float64 `json:"watts"`                      // the cards' draw at the last reading
	PerJoule float64 `json:"tokens_per_joule,omitempty"` // words per joule, when both were measured
	GPUOnly  bool    `json:"gpu_only"`
	Sensored bool    `json:"sensored"` // false when no sensor answers, and nothing is claimed
}

// powerReading is the seam tests replace: it reads the cards' power once.
// Only AMD cards answer today; a computer whose sensors say nothing reads
// as zero watts, and zero watts is never claimed as a measurement.
var powerReading = func() []monitor.Card { return monitor.Cards(os.DirFS("/")) }

// drewNow adds the cards' draw since the last reading to the total. The
// reading happens before the lock is taken, so a slow sensor never holds it.
func (e *Engine) drewNow(now time.Time, watts float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.drew.at.IsZero() && watts > 0 {
		if dt := now.Sub(e.drew.at); dt > 0 && dt < time.Hour {
			e.drew.joules += watts * dt.Seconds()
		}
	}
	e.drew.watts, e.drew.at = watts, now
}

// noteWrote adds what one answer wrote to the energy view's count. It is
// called wherever an answer is written that the relay does not deliver: a
// measuring round of a tuning, a private question, a sanity check, an answer
// a shape check dropped. The engine says how many tokens an answer wrote
// only when it says at all; an answer it says nothing of counts as nothing,
// and no claim is made on it.
func (e *Engine) noteWrote(n int64) {
	if n <= 0 {
		return
	}
	e.mu.Lock()
	e.drew.tokens += n
	e.mu.Unlock()
}

// energyViewLocked is what the GUI shows. The caller holds the lock.
func (e *Engine) energyViewLocked() energyView {
	v := energyView{Joules: e.drew.joules, Tokens: e.drew.tokens, Watts: e.drew.watts, GPUOnly: true}
	if e.drew.at.IsZero() {
		return v // nothing read yet: no claim at all
	}
	v.Sensored = e.drew.watts > 0 || e.drew.joules > 0
	if e.drew.joules > 0 {
		v.PerJoule = float64(e.drew.tokens) / e.drew.joules
	}
	return v
}
