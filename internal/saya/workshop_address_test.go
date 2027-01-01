package saya

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An exported worker kit records the address Saya really uses, which may not
// be port 8411, and its module.json can still be registered as it is.
func TestWorkerKitRecordsSayasAddress(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	server := httptest.NewServer(e.ForUser(func() {}))
	defer server.Close()
	e.Address = "http://127.0.0.1:8421"
	c, k := windowToken(t, e, server.URL)
	manifest := `{"schema":1,"id":"art-worker","name":"Art","offers":["art.test"]}`
	status, out := ask(t, "POST", server.URL+"/api/workshop/export", manifest, "Cookie", c, "X-Saya", k, "Content-Type", "application/json")
	var kit struct{ Folder string }
	if status != 200 || json.Unmarshal([]byte(out), &kit) != nil {
		t.Fatal(status, out)
	}
	data, _ := os.ReadFile(filepath.Join(kit.Folder, "module.json"))
	var spec struct {
		SayaURL string `json:"saya_url"`
	}
	if json.Unmarshal(data, &spec); spec.SayaURL != e.Address {
		t.Errorf("module.json names %q, want %q: %s", spec.SayaURL, e.Address, data)
	}
	if readme, _ := os.ReadFile(filepath.Join(kit.Folder, "README.md")); !strings.Contains(string(readme), e.Address) {
		t.Errorf("the README does not name Saya's address:\n%s", readme)
	}
	if _, err := validateSpec(data); err != nil {
		t.Errorf("the kit's module.json cannot be registered again: %v", err)
	}
}
