package saya

// Tests for guards that no other test protected: each one fails when the
// guard it names is taken out (lane 4's mutation check, L4-L8).

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Housekeeping keeps leases with no end: without that, the memory Saya holds
// for a connected module is ended on the next five-second tick.
func TestHousekeepingKeepsConnectionLeases(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	l, err := e.Lease(context.Background(), "fyia", 0, 1024, 0) // as Connect does: no end
	if err != nil {
		t.Fatal(err)
	}
	e.housekeeping()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, x := range e.leases {
		if x.ID == l.ID {
			return
		}
	}
	t.Error("housekeeping ended the memory held for a connected module")
}

// The gate hands the place on when a caller's turn comes at the moment it
// hangs up. Without that, the place is lost for good, and after as many such
// races as the model has places, it never answers again.
func TestGateHungUpAtTheTurnGivesThePlaceOn(t *testing.T) {
	g := newGate(&fair{}, 1)
	for i := 0; i < 200; i++ {
		if err := g.enter(context.Background(), "a"); err != nil { // take the only place
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		got := make(chan error, 1)
		go func() { got <- g.enter(ctx, "b") }()
		for g.queue() == 0 {
			time.Sleep(time.Millisecond)
		}
		// Hang up and hand the place on in one step, so both are ready when the waiter wakes.
		g.fair.mu.Lock()
		cancel()
		g.done("a")
		g.fair.mu.Unlock()
		if err := <-got; err == nil {
			g.leave("b", 0, 1) // b took its turn normally
		}
		g.fair.mu.Lock()
		busy := g.busy
		g.fair.mu.Unlock()
		if busy != 0 {
			t.Fatalf("round %d: %d place(s) lost after a caller hung up at its turn", i, busy)
		}
	}
}

// An owner's step made from an older revision of the project is refused.
func TestBoardRefusesAStaleRevision(t *testing.T) {
	e, p, rows := boardEngine(t)
	if _, err := e.board(workRequest{Project: p.ID, Revision: p.Revision - 1, ID: rows[0].ID, Action: "dispatch"}, "", ""); err == nil {
		t.Error("a dispatch from an older project revision was accepted")
	}
}

// An accepted task stays accepted.
func TestBoardKeepsAcceptedTasks(t *testing.T) {
	e, p, rows := boardEngine(t)
	step := func(act, who, key, note string) {
		t.Helper()
		if _, err := e.board(workRequest{Project: p.ID, Revision: p.Revision, ID: rows[0].ID, Action: act, Note: note}, who, key); err != nil {
			t.Fatalf("%s: %v", act, err)
		}
	}
	step("dispatch", "", "", "")
	step("claim", "fyia", "one", "")
	step("submit", "fyia", "one", "done")
	step("accept", "", "", "checked")
	if _, err := e.board(workRequest{Project: p.ID, Revision: p.Revision, ID: rows[0].ID, Action: "cancel"}, "", ""); err == nil {
		t.Error("an accepted task was cancelled")
	}
}

// Close waits for models that are still starting: a pack in its answer check
// when Saya closes leaves no program behind once Close returns.
func TestCloseStopsAModelThatIsStillStarting(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	breakPacks(t, e, "slow")
	loaded := make(chan error, 1)
	go func() { loaded <- e.Load(packID) }()
	dir := os.Getenv("SAYA_TEST_DIR")
	// The stand-in has started and been asked its first answer.
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "answered")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the pack never reached its answer check")
		}
	}
	uses, _ := filepath.Glob(filepath.Join(dir, "*.use"))
	e.Close()
	for _, u := range uses {
		pid, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(u), ".use"))
		if err != nil {
			continue
		}
		if syscall.Kill(pid, 0) == nil {
			t.Errorf("the stand-in %d still runs after Close returned", pid)
		}
	}
	<-loaded
}

// A work.json written before tasks had a history, a milestone, a review
// flag or review fields still loads and works, and an old review still
// gates its task.
func TestBoardReadsOlderFiles(t *testing.T) {
	e, p, _ := boardEngine(t)
	old := `[{"id":"aaaaaaaaaaaa","project":"` + p.ID + `","revision":3,"module":"fyia","capability":"godot.inspect","task":"scene","criteria":"nodes","after":null,"state":"review","evidence":"done","qa":"bbbbbbbbbbbb","review":"","updated":"2026-12-01T10:00:00Z","bound":"` + hashKey("one") + `"},` +
		`{"id":"bbbbbbbbbbbb","project":"` + p.ID + `","revision":3,"module":"reviewer","capability":"qa.review","task":"Evaluate this submission independently.","criteria":"nodes","after":null,"state":"draft","evidence":"","qa":"","review":"","updated":"2026-12-01T10:00:00Z","bound":""}]`
	if err := os.WriteFile(filepath.Join(string(e.Home), "work.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, err := e.board(workRequest{Project: p.ID, Action: "list"}, "", "")
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	if _, err := e.board(workRequest{Project: p.ID, Revision: p.Revision, ID: "aaaaaaaaaaaa", Action: "accept", Note: "ok"}, "", ""); err == nil {
		t.Error("an old task was accepted before its review")
	}
	if _, err := e.board(workRequest{Project: p.ID, Revision: p.Revision, ID: "aaaaaaaaaaaa", Action: "return", Note: "redo"}, "", ""); err != nil {
		t.Fatal(err)
	}
	rows, _ = e.board(workRequest{Project: p.ID, Action: "list"}, "", "")
	for _, x := range rows {
		if x.ID == "bbbbbbbbbbbb" && x.State != "cancelled" {
			t.Errorf("the old review is %s after its task was returned", x.State)
		}
		if x.ID == "aaaaaaaaaaaa" && (x.State != "changes" || len(x.History) != 1) {
			t.Errorf("the old task: %+v", x)
		}
	}
}
