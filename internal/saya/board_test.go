package saya

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// boardRig talks to the real handlers: the owner through the window API with
// its cookie and token, and workers through the module task API with keys
// made on the module's tab.
type boardRig struct {
	t      *testing.T
	e      *Engine
	url    string
	cookie string
	token  string
}

func newBoardRig(t *testing.T) *boardRig {
	t.Helper()
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	t.Cleanup(s.Close)
	e.Address = s.URL
	c, k := windowToken(t, e, s.URL)
	return &boardRig{t: t, e: e, url: s.URL, cookie: c, token: k}
}

func (r *boardRig) owner(path string, body any) (int, string) {
	r.t.Helper()
	b, _ := json.Marshal(body)
	return ask(r.t, "POST", r.url+"/api/"+path, string(b), "Cookie", r.cookie, "X-Saya", r.token, "Content-Type", "application/json")
}

func (r *boardRig) mustOwner(path string, body any) string {
	r.t.Helper()
	code, out := r.owner(path, body)
	if code != 200 {
		r.t.Fatalf("owner %s: %d %s", path, code, out)
	}
	return out
}

func (r *boardRig) worker(key string, body any) (int, string) {
	r.t.Helper()
	b, _ := json.Marshal(body)
	return ask(r.t, "POST", r.url+"/saya/v1/tasks", string(b), "Authorization", "Bearer "+key, "Content-Type", "application/json")
}

// register adds a module with one capability and returns its dedicated key.
func (r *boardRig) register(id, capability string) string {
	r.t.Helper()
	r.mustOwner("workshop/register", map[string]any{"schema": 1, "id": id, "name": id, "offers": []string{capability}})
	var k struct{ Key string }
	json.Unmarshal([]byte(r.mustOwner("modules/"+id+"/key", map[string]any{})), &k)
	if k.Key == "" {
		r.t.Fatal("no key")
	}
	return k.Key
}

func (r *boardRig) project(title string) gameProject {
	r.t.Helper()
	var p gameProject
	json.Unmarshal([]byte(r.mustOwner("projects", map[string]any{"title": title, "brief": map[string]string{}})), &p)
	return p
}

func (r *boardRig) tasks(p gameProject, action string, extra map[string]any) (int, []workItem, string) {
	r.t.Helper()
	body := map[string]any{"action": action, "project": p.ID, "revision": p.Revision}
	for k, v := range extra {
		body[k] = v
	}
	code, out := r.owner("tasks", body)
	var res struct{ Items []workItem }
	json.Unmarshal([]byte(out), &res)
	return code, res.Items, out
}

func (r *boardRig) list(p gameProject) []workItem {
	r.t.Helper()
	_, items, _ := r.tasks(p, "list", nil)
	return items
}

// do runs an owner action that must succeed.
func (r *boardRig) do(p gameProject, action string, extra map[string]any) []workItem {
	r.t.Helper()
	code, items, out := r.tasks(p, action, extra)
	if code != 200 {
		r.t.Fatalf("%s: %d %s", action, code, out)
	}
	return items
}

func (r *boardRig) must(code int, out string) {
	r.t.Helper()
	if code != 200 {
		r.t.Fatalf("%d %s", code, out)
	}
}

func boardItem(module, capability, task string) map[string]any {
	return map[string]any{"module": module, "capability": capability, "task": task, "criteria": "observable result"}
}

// refusal reads the status and the machine-readable reason of a refused call.
func refusal(t *testing.T, code int, out string) (int, string) {
	t.Helper()
	var v struct {
		Reason string
		Error  struct{ Message string }
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.Error.Message == "" {
		t.Fatalf("not a task-board refusal: %d %s", code, out)
	}
	return code, v.Reason
}

// boardEngine is the smallest board: one project, a worker "fyia" with the
// key "one" and a "reviewer" with "three", and one drafted task.
func boardEngine(t *testing.T) (*Engine, gameProject, []workItem) {
	t.Helper()
	e := &Engine{Home: Home(t.TempDir()), state: firstState(), links: map[string]*link{}}
	dir := filepath.Join(string(e.Home), "projects")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := gameProject{ID: "22222222222222222222222222222222", Revision: 3, Brief: map[string]string{}}
	if err := projectWrite(dir, p); err != nil {
		t.Fatal(err)
	}
	e.state.Modules = []Module{{ID: "fyia", KeyHash: hashKey("one")}, {ID: "reviewer", KeyHash: hashKey("three")}}
	e.state.Registry = map[string]manifest{"fyia": {Offers: []string{"godot.inspect"}}, "reviewer": {Offers: []string{"qa.review"}}}
	x := workItem{Task: "scene", Criteria: "nodes", Module: "fyia", Capability: "godot.inspect"}
	if _, err := e.board(workRequest{Project: p.ID, Revision: p.Revision, Action: "plan", Items: []workItem{x}}, "", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := e.board(workRequest{Project: p.ID, Action: "list"}, "", "")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	return e, p, rows
}

// A refusal says what kind it is: a key or permission problem never shares
// 409 with a state conflict, so a worker that retries on 409 does not retry
// something that will never work, and a cancelled task says so.
func TestTaskErrorsAreDistinguishable(t *testing.T) {
	r := newBoardRig(t)
	key := r.register("demo", "sample.check")
	p := r.project("Corsairs")
	r.do(p, "plan", map[string]any{"items": []any{boardItem("demo", "sample.check", "x")}})
	id := r.list(p)[0].ID
	r.do(p, "dispatch", map[string]any{"id": id})
	// The key Saya gives a program it starts does not open the board.
	r.e.mu.Lock()
	r.e.linkLocked("demo").key = hashKey("child-key")
	r.e.mu.Unlock()
	check := func(what string, code int, out string, status int, reason string) {
		t.Helper()
		if c, why := refusal(t, code, out); c != status || why != reason {
			t.Errorf("%s: got %d %q, want %d %q (%s)", what, c, why, status, reason, strings.TrimSpace(out))
		}
	}
	code, out := r.worker("child-key", map[string]any{"action": "list"})
	check("child key", code, out, 403, "child_key")
	code, out = r.worker(key, map[string]any{"action": "accept", "id": id, "note": "self-approve"})
	check("worker accept", code, out, 403, "forbidden")
	code, out = r.worker(key, map[string]any{"action": "submit", "id": id, "note": "done"})
	check("submit before claim", code, out, 409, "not_claimed")
	code, out = r.worker(key, map[string]any{"action": "claim", "id": "000000000000"})
	check("unknown task", code, out, 404, "unknown_task")
	r.must(r.worker(key, map[string]any{"action": "claim", "id": id}))
	code, out = r.worker(key, map[string]any{"action": "submit", "id": id})
	check("submit without evidence", code, out, 400, "missing_note")
	r.do(p, "cancel", map[string]any{"id": id})
	code, out = r.worker(key, map[string]any{"action": "submit", "id": id, "note": "done"})
	check("submit after cancel", code, out, 409, "cancelled")
	if !strings.Contains(out, "cancelled") {
		t.Errorf("a cancelled task should say so: %s", out)
	}
	code, _, out = r.tasks(p, "dispatch", map[string]any{"id": "000000000000"})
	check("owner, unknown task", code, out, 404, "unknown_task")
	code, _, out = r.tasks(gameProject{ID: p.ID, Revision: p.Revision - 1}, "dispatch", map[string]any{"id": id})
	check("owner, older revision", code, out, 409, "stale_revision")
}

// A task sent to an older key of the module says so, rather than "unknown".
func TestTaskBoundToAnOlderKeySaysSo(t *testing.T) {
	r := newBoardRig(t)
	r.register("demo", "sample.check")
	p := r.project("Corsairs")
	r.do(p, "plan", map[string]any{"items": []any{boardItem("demo", "sample.check", "x")}})
	id := r.list(p)[0].ID
	r.do(p, "dispatch", map[string]any{"id": id})
	var k struct{ Key string }
	json.Unmarshal([]byte(r.mustOwner("modules/demo/key", map[string]any{})), &k)
	code, out := r.worker(k.Key, map[string]any{"action": "claim", "id": id})
	if c, why := refusal(t, code, out); c != 403 || why != "stale_key" {
		t.Errorf("got %d %q: %s", c, why, out)
	}
}
