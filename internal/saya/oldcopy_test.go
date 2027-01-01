package saya

import (
	"errors"
	"testing"
)

// The offer to remove an earlier Saya goes once it is answered, and stays
// when removing failed.
func TestOldCopyIsOfferedUntilAnswered(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	if e.Snapshot().OldCopy {
		t.Error("offered without an earlier Saya")
	}
	var fail error = errors.New("no permission")
	removed := 0
	e.OfferOldCopy(func() error { removed++; return fail })
	if err := e.AnswerOldCopy(true); err == nil || !e.Snapshot().OldCopy {
		t.Errorf("a failed removal was not reported, or ended the offer: %v", err)
	}
	fail = nil
	if err := e.AnswerOldCopy(true); err != nil || e.Snapshot().OldCopy || removed != 2 {
		t.Errorf("removal: %v, still offered %v, %d calls", err, e.Snapshot().OldCopy, removed)
	}
	e.OfferOldCopy(func() error { t.Error("removed though the user keeps it"); return nil })
	if err := e.AnswerOldCopy(false); err != nil || e.Snapshot().OldCopy || !e.state.KeepOldCopy {
		t.Errorf("keeping it: %v, still offered %v", err, e.Snapshot().OldCopy)
	}
}
