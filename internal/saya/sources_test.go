package saya

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const tinyPNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

func (r *boardRig) upload(id, name, body string) (int, string) {
	r.t.Helper()
	return ask(r.t, "POST", r.url+"/api/projects/"+id+"/files?name="+name, body, "Cookie", r.cookie, "X-Saya", r.token)
}

// A picture goes into the project's own folder, comes back unchanged, and is
// deleted when a save no longer names it.
func TestProjectPicturesAndSources(t *testing.T) {
	r := newBoardRig(t)
	p := r.project("Ferry")
	code, out := r.upload(p.ID, "..%2F..%2Fharbour.png", tinyPNG)
	r.must(code, out)
	var s source
	json.Unmarshal([]byte(out), &s)
	if s.Kind != "image" || s.Name != "harbour.png" || s.File != s.ID+".png" {
		t.Fatalf("the picture became %+v", s)
	}
	dir := filepath.Join(string(r.e.Home), "projects", p.ID)
	get := func() (int, string) {
		return ask(t, "GET", r.url+"/api/projects/"+p.ID+"/files/"+s.File, "", "Cookie", r.cookie, "X-Saya", r.token)
	}
	if code, out := get(); code != 200 || out != tinyPNG {
		t.Fatalf("the picture came back as %d %q", code, out)
	}
	if code, _ := ask(t, "GET", r.url+"/api/projects/"+p.ID+"/files/"+s.File, ""); code != 403 {
		t.Fatalf("a stranger saw the picture: %d", code)
	}
	s.Use, s.Note = "Place", "the fog"
	p.Sources = []source{s, {ID: "00112233445a", Kind: "link", Name: "x", URL: "https://example.com/a"}}
	p.Interview.Choices = map[string][]string{"genre": {"Simulation"}, "3.1": {"By vehicle"}}
	var saved gameProject
	json.Unmarshal([]byte(r.mustOwner("projects", p)), &saved)
	_, out = ask(t, "GET", r.url+"/api/projects/"+p.ID, "", "Cookie", r.cookie, "X-Saya", r.token)
	var again gameProject
	json.Unmarshal([]byte(out), &again)
	if len(again.Sources) != 2 || again.Sources[0] != s || again.Interview.Choices["3.1"][0] != "By vehicle" || again.Folder == "" {
		t.Fatalf("the project came back as %s", out)
	}
	if b, _ := os.ReadFile(dir + ".json"); strings.Contains(string(b), `"folder"`) {
		t.Error("the folder's place was saved in the project")
	}
	// A file that an upload has just brought is not touched by another save.
	_, out = r.upload(p.ID, "notes.md", "<h1>Notes</h1>")
	var fresh source
	json.Unmarshal([]byte(out), &fresh)
	again.Sources = again.Sources[1:]
	r.mustOwner("projects", again)
	if code, _ := get(); code != 404 {
		t.Errorf("a removed picture is still there: %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, fresh.File)); err != nil || !strings.HasSuffix(fresh.File, ".md") {
		t.Errorf("a fresh upload was lost: %+v %v", fresh, err)
	}
}

func TestProjectSourcesRefuseWhatTheyCannotKeep(t *testing.T) {
	r := newBoardRig(t)
	p := r.project("Ferry")
	for name, body := range map[string]string{
		"a.png": "<svg xmlns='http://www.w3.org/2000/svg'><script/></svg>", "b.html": "<html></html>", "c.png": "\x7fELF\x01\x02\x00\x00",
	} {
		if code, out := r.upload(p.ID, name, body); code != 415 {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	if code, _ := r.upload(p.ID, "empty.png", ""); code != 400 {
		t.Errorf("an empty file: %d", code)
	}
	if code, out := r.upload(p.ID, "big.png", tinyPNG+strings.Repeat("x", sourceBytes)); code != 413 {
		t.Errorf("a file that is too large: %d %s", code, out)
	}
	if code, _ := r.upload(strings.Repeat("0", 32), "a.png", tinyPNG); code != 404 {
		t.Errorf("a project that does not exist: %d", code)
	}
	if files, _ := os.ReadDir(filepath.Join(string(r.e.Home), "projects", p.ID)); len(files) != 0 {
		t.Errorf("refused files stayed: %v", files)
	}
	for _, s := range []source{
		{ID: "00112233445a", Kind: "link", URL: "javascript:alert(1)"},
		{ID: "00112233445a", Kind: "image", File: "../../saya.json"},
		{ID: "00112233445a", Kind: "other"},
		{ID: "x", Kind: "link", URL: "https://example.com"},
	} {
		q := p
		q.Sources = []source{s}
		if code, out := r.owner("projects", q); code != 400 {
			t.Errorf("%+v was saved: %d %s", s, code, out)
		}
	}
	if code, _ := ask(t, "GET", r.url+"/api/projects/"+p.ID+"/files/saya.json", "", "Cookie", r.cookie, "X-Saya", r.token); code != 404 {
		t.Errorf("another file was shown: %d", code)
	}
}
