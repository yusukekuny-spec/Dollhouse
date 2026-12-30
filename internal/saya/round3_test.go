package saya

import (
	"strings"
	"testing"
)

// Memory promised to a module counts against a load ahead, card by card: the
// model fits the free card, but not once a lease has the card's memory.
func TestWarmLeavesRoomPromisedToModules(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	e.mu.Lock()
	defer e.mu.Unlock()
	if why := e.warmFitsLocked(packID); why != "" {
		t.Fatalf("the model should fit the free card: %s", why)
	}
	card := e.cardPlaceLocked(0)
	free := int(e.computer.Cards[0].Free >> 20)
	e.leases = append(e.leases, &lease{ID: "l1", Module: "aria", Card: card, VRAM: free})
	why := e.warmFitsLocked(packID)
	if why == "" || !strings.Contains(why, "free") {
		t.Fatalf("memory promised to a module was not left for it: %q", why)
	}
}
