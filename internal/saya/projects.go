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
	// Choices holds the options picked for each question: the name of a brief
	// field for the essentials, the question's number for the others.
	Choices map[string][]string `json:"choices,omitempty"`
}

type gameProject struct {
	Interview interview         `json:"interview"`
	ID        string            `json:"id"`
	Revision  int               `json:"revision"`
	Title     string            `json:"title"`
	Brief     map[string]string `json:"brief"`
	Decisions []string          `json:"decisions"`
	Steps     []milestone       `json:"steps"`
	Sources   []source          `json:"sources,omitempty"`
	Updated   time.Time         `json:"updated"`
	Archived  bool              `json:"archived"`
	Folder    string            `json:"folder,omitempty"` // told to the window, never saved
}

var (
	projectID   = regexp.MustCompile("^[0-9a-f]{32}$")
	milestoneID = regexp.MustCompile("^[0-9a-f]{12}$")
)

// A project file holds at most 2 MiB, and a save may send that much. Decisions
// are kept for good, so each is short and there can be many.
const (
	projectLimit  = 2 << 20
	decisionLimit = 4000
	decisionBytes = 4 << 10
)

var errProjectTooLarge = errors.New("This project would take more than 2 MiB, the most Saya keeps in one project file. Shorten the brief, the interview answers or the decisions.")

func projectRead(dir, id string) (gameProject, error) {
	if !projectID.MatchString(id) {
		return gameProject{}, errors.New("invalid project ID")
	}
	return projectParse(filepath.Join(dir, id+".json"), id)
}

// projectParse reads one project file, which must be the project with this ID.
func projectParse(path, id string) (gameProject, error) {
	var p gameProject
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > projectLimit {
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
	if err != nil || len(data) > projectLimit {
		return errProjectTooLarge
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
	path := filepath.Join(dir, p.ID+".json")
	if _, err := projectParse(path, p.ID); err == nil { // only a good file becomes the backup
		keepCopy(path, filepath.Join(dir, ".saving-backup"), path+".bak")
	}
	if err = os.Rename(tmp.Name(), path); err == nil {
		syncDir(dir)
	}
	return err
}

// openProject reads a project. When its file is damaged and the copy that its
// last good save kept is fine, the damaged file is set aside under a dated
// name, the copy takes its place and a problem says so. Callers hold projectMu.
func (e *Engine) openProject(dir, id string) (gameProject, error) {
	p, err := projectRead(dir, id)
	if err == nil {
		return p, nil
	}
	if !projectID.MatchString(id) {
		return p, err
	}
	path := filepath.Join(dir, id+".json")
	if _, gone := os.Lstat(path); gone != nil {
		return p, err
	}
	back, bad := projectParse(path+".bak", id)
	if bad != nil {
		return p, err
	}
	damaged := path + ".damaged-" + time.Now().Format("20060102-150405")
	if os.Rename(path, damaged) != nil || projectWrite(dir, back) != nil {
		return p, err
	}
	e.problem("The project file "+filepath.Base(path)+" was damaged and was kept as "+filepath.Base(damaged)+". Saya went back to the copy from the last good save, so the latest changes to that project may be missing.", err)
	return back, nil
}

func (e *Engine) projects(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	dir := filepath.Join(string(e.Home), "projects")
	if r.Method == "GET" {
		e.projectMu.Lock()
		defer e.projectMu.Unlock()
		if id := r.PathValue("id"); id != "" {
			p, err := e.openProject(dir, id)
			if err != nil {
				fail(w, 404, err.Error())
				return
			}
			p.Folder = e.folderName(p.ID)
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
			p, err := e.openProject(dir, strings.TrimSuffix(file.Name(), ".json"))
			if err != nil {
				skipped++
				continue
			}
			p.Brief, p.Decisions, p.Steps, p.Sources = nil, nil, nil, nil
			p.Interview = interview{}
			items = append(items, p)
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Updated.After(items[j].Updated) })
		reply(w, 200, map[string]any{"items": items, "skipped": skipped})
		return
	}
	var p gameProject
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, projectLimit)).Decode(&p); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			fail(w, 413, errProjectTooLarge.Error())
		} else {
			fail(w, 400, "The request is not valid JSON.")
		}
		return
	}
	p.Title = strings.TrimSpace(p.Title)
	if e.readOnly || p.Title == "" || len(p.Title) > 300 || len(p.Steps) > 100 || len(p.Brief) > 32 || p.Brief == nil {
		fail(w, 400, "Check the title, brief and project limits.")
		return
	}
	if len(p.Decisions) > decisionLimit {
		fail(w, 400, "A project keeps up to 4,000 decisions.")
		return
	}
	for _, x := range p.Decisions {
		if len(x) > decisionBytes {
			fail(w, 400, "Keep each decision under 4 KiB.")
			return
		}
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
	if len(p.Interview.Choices) > 400 {
		fail(w, 400, "Interview exceeds 400 answers.")
		return
	}
	for key, picked := range p.Interview.Choices {
		if len(key) > 40 || len(picked) > 30 {
			fail(w, 400, "Pick fewer options for one question.")
			return
		}
		for _, x := range picked {
			if len(x) > 200 {
				fail(w, 400, "Pick one of the options that Saya shows.")
				return
			}
		}
	}
	if err := checkSources(p.Sources); err != nil {
		fail(w, 400, err.Error())
		return
	}
	p.Folder = ""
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
	var old gameProject
	if p.ID == "" && p.Revision == 0 {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			done(w, err)
			return
		}
		p.ID = hex.EncodeToString(id[:])
	} else {
		var err error
		old, err = e.openProject(dir, p.ID)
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
	if err := projectWrite(dir, p); errors.Is(err, errProjectTooLarge) {
		fail(w, 413, err.Error())
		return
	} else if err != nil {
		done(w, err)
		return
	}
	dropSources(dir, old, p)
	p.Folder = e.folderName(p.ID)
	reply(w, 200, p)
}
