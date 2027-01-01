package saya

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

//go:embed sdk/saya_worker.py
var workerSource []byte

type moduleSpec struct {
	Schema int      `json:"schema"`
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Role   string   `json:"role"`
	Offers []string `json:"offers"`
	// SayaURL is the address Saya had when it exported a kit, for the client's
	// default. Saya writes it and ignores it when a manifest is registered.
	SayaURL string `json:"saya_url,omitempty"`
}

var specID = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")

func validateSpec(data []byte) (moduleSpec, error) {
	var b moduleSpec
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&b) != nil || d.Decode(new(any)) != io.EOF || b.Schema != 1 || !specID.MatchString(b.ID) || slices.Contains([]string{"new", "saya", "constructor", "prototype"}, b.ID) || strings.TrimSpace(b.Name) == "" || len(b.Name) > 120 || len(b.Role) > 256 || len(b.Offers) == 0 || len(b.Offers) > 32 {
		return b, errors.New("expected a version 1 data-only manifest with a short ID, name and 1–32 capabilities")
	}
	for i, name := range b.Offers {
		if !capabilityName.MatchString(name) || slices.Contains(b.Offers[:i], name) {
			return b, errors.New("use unique lowercase capability names up to 64 characters")
		}
	}
	return b, nil
}

// This route cannot install code, set launch commands, issue keys or add senders.
func (e *Engine) workshop(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil {
		fail(w, 400, "Manifest too large.")
		return
	}
	b, err := validateSpec(data)
	if err != nil {
		done(w, err)
		return
	}
	switch r.PathValue("action") {
	case "validate":
		reply(w, 200, b)
	case "register":
		if e.readOnly {
			fail(w, 403, "Read-only workspace.")
			return
		}
		err = e.change(func(s *State) error {
			if _, ok := e.moduleLocked(b.ID); !ok {
				if len(s.Modules) >= 128 {
					return errors.New("module limit reached")
				}
				s.Modules = append(s.Modules, Module{ID: b.ID, Name: b.Name, Role: b.Role, Color: "#648b81", Priority: 2})
			}
			if s.Registry == nil {
				s.Registry = map[string]manifest{}
			}
			v := s.Registry[b.ID]
			for _, c := range b.Offers {
				if !slices.Contains(v.Offers, c) {
					v.Offers = append(slices.Clone(v.Offers), c)
				}
			}
			if len(v.Offers) > 32 {
				return errors.New("module already has too many capabilities")
			}
			if len(v.From) > 0 && len(s.Registry[b.ID].Offers) != len(v.Offers) {
				return errors.New("clear existing senders before expanding this module's capabilities")
			}
			s.Registry[b.ID] = v
			return nil
		})
		done(w, err)
	case "export":
		dir := filepath.Join(string(e.Home), "workshop")
		if err = os.MkdirAll(dir, 0700); err != nil {
			done(w, err)
			return
		}
		folder, err := os.MkdirTemp(dir, b.ID+"-")
		if err != nil {
			done(w, err)
			return
		}
		b.SayaURL = e.Address // where Saya really is, which may not be port 8411
		manifestJSON, _ := json.MarshalIndent(b, "", "  ")
		readme := "# Saya worker kit\n\nUse Python 3.10 or newer. Create a dedicated module key in Saya and enter it at the prompt.\n\nThe run command takes your Godot project with --game; Misa and Sadi put what they make there. The Fyia adapter runs under Fyia's own Python environment (server/.venv in the Fyia folder, made by ./fyia.sh status), which needs Python 3.11 or newer.\n\nRun python3 saya_worker.py list, then claim TASK_ID. Use export TASK_ID --output brief.json for a manual handoff. Submit evidence with submit TASK_ID or use fail TASK_ID: type or paste it and end with an empty line, or use --note-file FILE. Never execute task text as a command.\n"
		if e.Address != "" {
			readme += "\nSaya was at " + e.Address + " when this kit was made. The client uses that address unless you give --url or set SAYA_URL.\n"
		}
		for name, body := range map[string][]byte{"module.json": manifestJSON, "saya_worker.py": workerSource, "README.md": []byte(readme)} {
			if err = os.WriteFile(filepath.Join(folder, name), body, 0600); err != nil {
				os.RemoveAll(folder)
				done(w, err)
				return
			}
		}
		reply(w, 200, map[string]string{"folder": folder})
	default:
		fail(w, 404, "Unknown Workshop action.")
	}
}
