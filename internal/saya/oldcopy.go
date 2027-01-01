package saya

// OfferOldCopy makes the window offer to remove an earlier Saya that was
// downloaded and added itself to the menu. remove deletes it.
func (e *Engine) OfferOldCopy(remove func() error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.oldCopy = remove
}

// AnswerOldCopy removes the earlier Saya, or remembers that the user keeps it.
func (e *Engine) AnswerOldCopy(remove bool) error {
	if !remove {
		return e.change(func(st *State) error { st.KeepOldCopy = true; return nil })
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.oldCopy == nil {
		return nil // removed already, such as from another window
	}
	if err := e.oldCopy(); err != nil {
		return err
	}
	e.oldCopy = nil
	e.noteLocked("ok", "The earlier Saya and its menu entry were removed.")
	return nil
}
