package saya

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A milestone keeps its ID once it has one, so that tasks can name it.
type milestone struct {
	ID    string `json:"id,omitempty"`
	Task  string `json:"task"`
	Owner string `json:"owner"`
	Done  bool   `json:"done"`
}

type interview struct {
	Depth   string            `json:"depth"`
	Cursor  string            `json:"cursor"`
	Skip    []string          `json:"skip"`
	Answers map[string]string `json:"answers"`
}

type gameProject struct {
	Interview interview         `json:"interview"`
	ID        string            `json:"id"`
	Revision  int               `json:"revision"`
	Title     string            `json:"title"`
	Brief     map[string]string `json:"brief"`
	Decisions []string          `json:"decisions"`
	Steps     []milestone       `json:"steps"`
	Updated   time.Time         `json:"updated"`
	Archived  bool              `json:"archived"`
}

var (
	projectID   = regexp.MustCompile("^[0-9a-f]{32}$")
	milestoneID = regexp.MustCompile("^[0-9a-f]{12}$")
)

func projectRead(dir, id string) (gameProject, error) {
	var p gameProject
	if !projectID.MatchString(id) {
		return p, errors.New("invalid project ID")
	}
	path := filepath.Join(dir, id+".json")
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 2<<20 {
		return p, errors.New("cannot open this project file")
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &p) != nil || p.ID != id || p.Revision < 1 || p.Brief == nil {
		return p, errors.New("invalid project file, original preserved")
	}
	return p, nil
}

func projectWrite(dir string, p gameProject) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil || len(data) > 2<<20 {
		return errors.New("project exceeds the storage limit")
	}
	tmp, err := os.CreateTemp(dir, ".saving-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), filepath.Join(dir, p.ID+".json")); err == nil {
		syncDir(dir)
	}
	return err
}

func (e *Engine) projects(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	dir := filepath.Join(string(e.Home), "projects")
	if r.Method == "GET" {
		if id := r.PathValue("id"); id != "" {
			p, err := projectRead(dir, id)
			if err != nil {
				fail(w, 404, err.Error())
				return
			}
			reply(w, 200, p)
			return
		}
		files, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			done(w, err)
			return
		}
		items := []gameProject{}
		skipped := 0
		for _, file := range files {
			if !strings.HasSuffix(file.Name(), ".json") {
				continue
			}
			p, err := projectRead(dir, strings.TrimSuffix(file.Name(), ".json"))
			if err != nil {
				skipped++
				continue
			}
			p.Brief, p.Decisions, p.Steps = nil, nil, nil
			p.Interview = interview{}
			items = append(items, p)
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Updated.After(items[j].Updated) })
		reply(w, 200, map[string]any{"items": items, "skipped": skipped})
		return
	}
	p, ok := read[gameProject](w, r)
	if !ok {
		return
	}
	p.Title = strings.TrimSpace(p.Title)
	if e.readOnly || p.Title == "" || len(p.Title) > 300 || len(p.Steps) > 100 || len(p.Brief) > 32 || p.Brief == nil || len(p.Decisions) > 500 {
		fail(w, 400, "Check the title, brief and project limits.")
		return
	}
	if len(p.Interview.Answers) > 400 || len(p.Interview.Skip) > 20 {
		fail(w, 400, "Interview exceeds 400 answers or 20 sections.")
		return
	}
	for _, answer := range p.Interview.Answers {
		if len(answer) > 2000 {
			fail(w, 400, "Shorten the interview answer.")
			return
		}
	}
	seen := map[string]bool{}
	for i, x := range p.Steps {
		if strings.TrimSpace(x.Task) == "" || len(x.Task) > 2000 || len(x.Owner) > 256 {
			fail(w, 400, "Each milestone needs a short description.")
			return
		}
		if x.ID == "" { // a new milestone, or one saved before milestones had IDs
			x.ID = newID()
			p.Steps[i].ID = x.ID
		}
		if !milestoneID.MatchString(x.ID) || seen[x.ID] {
			fail(w, 400, "Each milestone needs its own ID. Open the project again and redo the change.")
			return
		}
		seen[x.ID] = true
	}
	for _, x := range p.Brief {
		if len(x) > 32768 {
			fail(w, 400, "Shorten the brief to 32 KiB per field.")
			return
		}
	}
	e.projectMu.Lock()
	defer e.projectMu.Unlock()
	if p.ID == "" && p.Revision == 0 {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			done(w, err)
			return
		}
		p.ID = hex.EncodeToString(id[:])
	} else {
		old, err := projectRead(dir, p.ID)
		if err != nil || old.Revision != p.Revision {
			fail(w, 409, "Project changed or unavailable. Copy your edits before reopening it.")
			return
		}
		for i, decision := range old.Decisions {
			if i >= len(p.Decisions) || p.Decisions[i] != decision {
				fail(w, 409, "Preserve past decisions and append a correction.")
				return
			}
		}
	}
	p.Revision++
	p.Updated = time.Now().UTC()
	if err := os.MkdirAll(dir, 0700); err != nil {
		done(w, err)
		return
	}
	if err := projectWrite(dir, p); err != nil {
		done(w, err)
		return
	}
	reply(w, 200, p)
}
