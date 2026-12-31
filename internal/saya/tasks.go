package saya

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Work remains separate from snapshots, prompts and the ephemeral message bus.
type workItem struct {
	ID         string    `json:"id"`
	Project    string    `json:"project"`
	Revision   int       `json:"revision"`
	Module     string    `json:"module"`
	Capability string    `json:"capability"`
	Task       string    `json:"task"`
	Criteria   string    `json:"criteria"`
	After      []string  `json:"after"`
	State      string    `json:"state"`
	Evidence   string    `json:"evidence"`
	QA         string    `json:"qa"`
	Review     string    `json:"review"`
	Updated    time.Time `json:"updated"`
}
type assignment struct {
	workItem
	Bound string `json:"bound"`
}
type workRequest struct {
	Chain    bool
	Action   string
	Project  string
	Revision int
	ID       string
	Items    []workItem
	Note     string
}

func (e *Engine) readBoard() ([]assignment, error) {
	var jobs []assignment
	data, err := os.ReadFile(filepath.Join(string(e.Home), "work.json"))
	if os.IsNotExist(err) {
		return []assignment{}, nil
	}
	if err != nil || json.Unmarshal(data, &jobs) != nil {
		return nil, errors.New("cannot read work.json, file preserved")
	}
	return jobs, nil
}

func (e *Engine) writeBoard(jobs []assignment) error {
	if e.readOnly {
		return errors.New("read-only workspace")
	}
	data, err := json.Marshal(jobs)
	if err != nil || len(data) > 32<<20 {
		return errors.New("work history exceeds 32 MiB")
	}
	f, err := os.CreateTemp(string(e.Home), ".work-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(string(e.Home), "work.json")); err == nil {
		syncDir(string(e.Home))
	}
	return err
}

func readyForWork(jobs []assignment, item workItem) bool {
	for _, id := range item.After {
		if !slices.ContainsFunc(jobs, func(j assignment) bool { return j.Project == item.Project && j.ID == id && j.State == "accepted" }) {
			return false
		}
	}
	return true
}

// State transitions serialize with project saves. Workers never receive project files.
func (e *Engine) board(b workRequest, worker, key string) ([]workItem, error) {
	e.projectMu.Lock()
	defer e.projectMu.Unlock()
	jobs, err := e.readBoard()
	if err != nil {
		return nil, err
	}
	var p gameProject
	if worker == "" {
		p, err = projectRead(filepath.Join(string(e.Home), "projects"), b.Project)
		if err != nil {
			return nil, err
		}
		if b.Action != "list" && b.Action != "cancel" && (p.Archived || p.Revision != b.Revision) {
			return nil, errors.New("restore or reopen the current project revision")
		}
	} else if b.Action != "list" && b.Action != "claim" && b.Action != "submit" && b.Action != "fail" {
		return nil, errors.New("worker action not allowed")
	}
	e.mu.Lock()
	locked := true
	defer func() {
		if locked {
			e.mu.Unlock()
		}
	}()
	save := func() error { locked = false; e.mu.Unlock(); return e.writeBoard(jobs) }
	if worker != "" {
		m, ok := e.moduleLocked(worker)
		if !ok || m.KeyHash == "" || m.KeyHash != hashKey(key) {
			return nil, errors.New("use the current dedicated module key")
		}
	}
	allowed := func(j assignment) bool {
		m, ok := e.moduleLocked(j.Module)
		return ok && m.KeyHash != "" && m.KeyHash == j.Bound && slices.Contains(e.state.Registry[j.Module].Offers, j.Capability)
	}
	now := time.Now().UTC()
	if b.Action == "list" {
		out := []workItem{}
		for _, j := range jobs {
			if worker == "" {
				if j.Project == p.ID {
					out = append(out, j.workItem)
				}
			} else if j.Module == worker && (j.State == "queued" || j.State == "running") && allowed(j) {
				out = append(out, j.workItem)
			}
		}
		return out, nil
	}
	if b.Action == "plan" {
		if len(b.Items) == 0 || len(b.Items) > 100 || len(jobs)+len(b.Items) > 4096 {
			return nil, errors.New("choose 1–100 tasks within the workspace limit")
		}
		for n, x := range b.Items {
			if b.Chain && n > 0 {
				x.After = []string{jobs[len(jobs)-1].ID}
			}
			if strings.TrimSpace(x.Task) == "" || len(x.Task) > 16384 || strings.TrimSpace(x.Criteria) == "" || len(x.Criteria) > 4096 || len(x.Module) > 128 || !capabilityName.MatchString(x.Capability) || len(x.After) > 100 {
				return nil, errors.New("each task needs a capability, a brief up to 16 KiB and acceptance criteria up to 4 KiB")
			}
			for _, id := range x.After {
				if !slices.ContainsFunc(jobs, func(j assignment) bool { return j.Project == p.ID && j.ID == id && j.State != "cancelled" }) {
					return nil, errors.New("invalid prerequisite")
				}
			}
			x.QA = ""
			x.ID, x.Project, x.Revision, x.Updated = newID(), p.ID, p.Revision, now
			x.State, x.Evidence, x.Review = "draft", "", ""
			jobs = append(jobs, assignment{workItem: x})
		}
		return nil, save()
	}
	if len(b.Note) > 16384 {
		return nil, errors.New("limit the result to 16 KiB")
	}
	for i := range jobs {
		j := &jobs[i]
		if j.ID != b.ID {
			continue
		}
		if worker != "" {
			if worker != j.Module || !allowed(*j) {
				break
			}
		} else if j.Project != p.ID {
			break
		}
		switch b.Action {
		case "dispatch":
			if j.State != "draft" && j.State != "failed" && j.State != "changes" {
				return nil, errors.New("only draft or returned tasks can be sent")
			}
			if !readyForWork(jobs, j.workItem) {
				return nil, errors.New("accept all prerequisites before dispatch")
			}
			m, ok := e.moduleLocked(j.Module)
			if !ok || m.KeyHash == "" || !slices.Contains(e.state.Registry[j.Module].Offers, j.Capability) {
				return nil, errors.New("configure this module, its key and its capability in Workshop first")
			}
			j.Bound, j.State, j.Revision = m.KeyHash, "queued", p.Revision
		case "claim":
			if j.State != "queued" {
				return nil, errors.New("task already claimed or cancelled")
			}
			j.State = "running"
		case "submit", "fail":
			if j.State != "running" || strings.TrimSpace(b.Note) == "" {
				return nil, errors.New("claim first and include evidence")
			}
			j.Evidence, j.State = b.Note, "review"
			if b.Action == "fail" {
				j.State = "failed"
			}
		case "qa":
			if j.State != "review" || j.Module == "reviewer" || j.QA != "" || len(jobs) >= 4096 {
				return nil, errors.New("review unavailable")
			}
			j.QA = newID()
			review := workItem{ID: j.QA, Project: p.ID, Revision: p.Revision, Module: "reviewer", Capability: "qa.review", State: "draft", Updated: now,
				Task: "Evaluate this submission independently. Report unmet criteria and observations.\n" + j.Task + "\nSubmitted evidence:\n" + j.Evidence, Criteria: j.Criteria}
			jobs = append(jobs, assignment{workItem: review})
			return nil, save()
		case "accept", "return":
			if b.Action == "accept" && j.QA != "" && !slices.ContainsFunc(jobs, func(x assignment) bool { return x.ID == j.QA && x.State == "accepted" }) {
				return nil, errors.New("finish the independent QA review first, or return the task for changes")
			}
			if b.Action == "return" {
				j.QA = ""
			}
			if j.State != "review" || strings.TrimSpace(b.Note) == "" {
				return nil, errors.New("review the evidence and record your verification")
			}
			j.Review, j.State = b.Note, "accepted"
			if b.Action == "return" {
				j.State = "changes"
			}
		case "cancel":
			if j.State == "accepted" || j.State == "cancelled" {
				return nil, errors.New("task already closed")
			}
			j.State = "cancelled"
		default:
			return nil, errors.New("unknown task action")
		}
		j.Updated = now
		return []workItem{j.workItem}, save()
	}
	return nil, errors.New("task unavailable")
}

func (e *Engine) taskAPI(w http.ResponseWriter, r *http.Request, m Module) {
	b, ok := read[workRequest](w, r)
	if !ok {
		return
	}
	rows, err := e.board(b, m.ID, secret(r))
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	reply(w, 200, map[string]any{"items": rows})
}
