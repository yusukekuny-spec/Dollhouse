package benchmark

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Store keeps saved reports, one JSON file each, in one folder, so that a
// measurement made today can be compared with one made next month.
type Store struct{ Dir string }

// Saved is what List finds about one stored report, without reading it whole.
type Saved struct {
	Name   string    `json:"name"`
	At     time.Time `json:"at"`
	Source string    `json:"source"`
	Model  string    `json:"model"`
}

// A name is a file name and nothing more: letters, digits, dots, dashes and
// underscores, starting with a letter or a digit.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// checkName says whether a name is safe to keep as a file.
func checkName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("%q is not a name a report can be kept under: use letters, digits, dots, dashes and underscores", name)
	}
	return nil
}

// NewStore opens the folder where reports are kept, making it if needed.
func NewStore(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("there is no folder to keep reports in")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

// Save keeps a report under a name, replacing any report already there. The
// write goes through a temporary file first, so a report is never half there.
func (s *Store) Save(name string, r Report) error {
	if err := checkName(name); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	part := filepath.Join(s.Dir, name+".json.part")
	if err := os.WriteFile(part, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(part, filepath.Join(s.Dir, name+".json"))
}

// Load reads back a report kept under a name.
func (s *Store) Load(name string) (Report, error) {
	if err := checkName(name); err != nil {
		return Report{}, err
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, name+".json"))
	if err != nil {
		return Report{}, err
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return Report{}, fmt.Errorf("the report %q could not be read: %w", name, err)
	}
	return r, nil
}

// List names what is kept, newest first.
func (s *Store) List() ([]Saved, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	var out []Saved
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".json")
		r, err := s.Load(name)
		if err != nil {
			continue // one unreadable file does not hide the rest
		}
		out = append(out, Saved{Name: name, At: r.At, Source: r.Source, Model: r.Model})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}

// Delete removes the report kept under a name.
func (s *Store) Delete(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(s.Dir, name+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("there is no report kept under %q", name)
	}
	return err
}
