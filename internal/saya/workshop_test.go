package saya

import (
	"archive/zip"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkspaceOwnerBoundaries(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	server := httptest.NewServer(e.ForUser(func() {}))
	defer server.Close()
	e.Address = server.URL
	c, k := windowToken(t, e, server.URL)
	post := func(path, body string, want int) string {
		t.Helper()
		status, out := ask(t, "POST", server.URL+"/api/"+path, body, "Cookie", c, "X-Saya", k, "Content-Type", "application/json")
		if status != want {
			t.Fatalf("%s %d: %s", path, status, out)
		}
		return out
	}
	manifest := "{\"schema\":1,\"id\":\"art-worker\",\"name\":\"Art\",\"offers\":[\"art.test\"]}"
	if code, _ := ask(t, "POST", server.URL+"/api/workshop/register", manifest); code < 400 {
		t.Fatal("unprotected registration")
	}
	post("workshop/register", strings.Replace(manifest, "{", "{\"command\":\"ignore\",", 1), 400)
	post("workshop/register", manifest, 200)
	post("workshop/export", manifest, 200)
	m, ok := e.module("art-worker")
	if !ok || m.Command != "" || m.KeyHash != "" {
		t.Fatal("unexpected authority")
	}
	var p gameProject
	if err := json.Unmarshal([]byte(post("projects", `{"title":"Demo","brief":{},"decisions":["Keep"],"interview":{"answers":{"0.0":"private"}}}`, 200)), &p); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p)
	post("projects", string(b), 200)
	post("projects", string(b), 409)
	var result struct{ File string }
	if err := json.Unmarshal([]byte(post("report?save=1", "{}", 200)), &result); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(result.File)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, file := range z.File {
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil || strings.Contains(string(data), "private") {
			t.Fatal("invalid report or project leaked", file.Name)
		}
	}
	var key struct{ Key string }
	if err := json.Unmarshal([]byte(post("modules/art-worker/key", "{}", 200)), &key); err != nil || key.Key == "" {
		t.Fatal("missing key")
	}
	var board struct{ Items []workItem }
	query := func(action, id string) string {
		req, _ := json.Marshal(workRequest{Action: action, Project: p.ID, Revision: 2, ID: id, Items: []workItem{{Task: "review", Module: "art-worker", Capability: "art.test", Criteria: "shape"}}})
		return post("tasks", string(req), 200)
	}
	query("plan", "")
	if err := json.Unmarshal([]byte(query("list", "")), &board); err != nil || len(board.Items) != 1 {
		t.Fatal("missing task")
	}
	query("dispatch", board.Items[0].ID)
	if code, out := ask(t, "POST", server.URL+"/saya/v1/tasks", `{"action":"list"}`, "Authorization", "Bearer "+key.Key); code != 200 || !strings.Contains(out, board.Items[0].ID) || strings.Contains(out, "private") {
		t.Fatal(code, out)
	}
	if code, _ := ask(t, "POST", server.URL+"/saya/v1/tasks", `{"action":"list"}`); code != 401 {
		t.Fatal("missing key allowed")
	}
}
