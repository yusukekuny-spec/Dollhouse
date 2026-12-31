package saya

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBoardWorkflow(t *testing.T) {
	e := &Engine{Home: Home(t.TempDir()), state: firstState()}
	dir := filepath.Join(string(e.Home), "projects")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := gameProject{ID: "11111111111111111111111111111111", Revision: 1, Brief: map[string]string{}}
	if err := projectWrite(dir, p); err != nil {
		t.Fatal(err)
	}
	e.state.Modules = []Module{{ID: "fyia", KeyHash: hashKey("one")}, {ID: "misa", KeyHash: hashKey("two")}}
	e.state.Modules = append(e.state.Modules, Module{ID: "reviewer", KeyHash: hashKey("three")})
	e.state.Registry = map[string]manifest{"reviewer": {Offers: []string{"qa.review"}}, "fyia": {Offers: []string{"godot.inspect"}}}
	x := workItem{Task: "scene", Criteria: "nodes", Module: "fyia", Capability: "godot.inspect"}
	request := workRequest{Project: p.ID, Revision: 1, Action: "plan", Items: []workItem{x, x}, Chain: true}
	if _, err := e.board(request, "", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := e.board(workRequest{Project: p.ID, Action: "list"}, "", "")
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	perform := func(index int, act, who, key, note string, want bool) {
		t.Helper()
		_, err := e.board(workRequest{Project: p.ID, Revision: 1, ID: rows[index].ID, Action: act, Note: note}, who, key)
		if (err == nil) != want {
			t.Fatalf("%s %s unexpected: %v", act, who, err)
		}
	}
	perform(1, "dispatch", "", "", "", false)
	perform(0, "dispatch", "", "", "", true)
	perform(0, "claim", "misa", "two", "", false)
	perform(0, "claim", "fyia", "wrong", "", false)
	perform(0, "accept", "fyia", "one", "ok", false)
	perform(0, "claim", "fyia", "one", "", true)
	perform(0, "claim", "fyia", "one", "", false)
	perform(0, "submit", "fyia", "one", "", false)
	perform(0, "submit", "fyia", "one", "root exists", true)
	perform(1, "dispatch", "", "", "", false)
	perform(0, "qa", "", "", "", true)
	perform(0, "accept", "", "", "confirmed", false)
	rows, err = e.board(workRequest{Project: p.ID, Action: "list"}, "", "")
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	perform(2, "dispatch", "", "", "", true)
	perform(2, "claim", "fyia", "one", "", false)
	perform(2, "claim", "reviewer", "three", "", true)
	perform(2, "submit", "reviewer", "three", "scene checked", true)
	perform(2, "accept", "", "", "verified", true)
	perform(0, "accept", "", "", "confirmed", true)
	perform(1, "dispatch", "", "", "", true)
	e.state.Modules[0].KeyHash = hashKey("rotated")
	perform(1, "claim", "fyia", "rotated", "", false)
	perform(1, "cancel", "", "", "", true)
}
