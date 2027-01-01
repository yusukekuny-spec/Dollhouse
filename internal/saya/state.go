// Package saya is the engine: it loads models, tunes them, shares the
// computer's memory between models and modules, and answers their requests.
package saya

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"dollhouse/engine/internal/llama"
)

// Goals, in the words the user picks from.
var Goals = []string{"balanced", "fast", "long", "many"}

// Settings are the user's choices. Zero values mean "Saya decides".
type Settings struct {
	Goal        string   `json:"goal"`
	Mode        string   `json:"mode,omitempty"` // what to care about most: see Modes; "" is auto
	Context     int      `json:"context"`        // tokens, 0 for automatic
	AutoTune    bool     `json:"auto_tune"`      // tune new models by itself when idle
	KeepRunning bool     `json:"keep_running"`   // reload a model smaller when a module takes memory
	SleepAfter  int      `json:"sleep_after"`    // minutes without use before a model is unloaded, 0 for never
	Default     string   `json:"default"`        // the model for requests that name none
	Folders     []string `json:"folders"`        // more places to look for models
	// EngineUpdates is what to do about a newer engine: "ask", which empty
	// means too, "auto" to test and use it when idle, or "off".
	EngineUpdates string   `json:"engine_updates,omitempty"`
	NoImages      []string `json:"no_images"` // models that should not load their picture part
}

// Server is an AI program other than llama.cpp that Saya starts and stops.
type Server struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"` // {port} is replaced
	Health  string `json:"health"`  // path that answers when it is ready
	Model   string `json:"model"`   // the name it expects in requests, may be empty
	VRAM    int    `json:"vram"`    // MiB
	RAM     int    `json:"ram"`     // MiB
	// Env names settings from Saya's environment that it gets, beyond the usual ones.
	Env []string `json:"env,omitempty"`
}

// Module is a program that uses Saya.
type Module struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	About    string `json:"about"`
	Color    string `json:"color"`
	Command  string `json:"command"`  // starts it; empty when the user starts it
	Folder   string `json:"folder"`   // where the command runs
	URL      string `json:"url"`      // where it answers, may be empty
	VRAM     int    `json:"vram"`     // MiB it needs while connected
	RAM      int    `json:"ram"`      // MiB
	Priority int    `json:"priority"` // 1 low, 2 normal, 3 high
	Model    string `json:"model"`    // preferred model
	// Directs is kept so that older saya.json files load. It does nothing now:
	// the raw relay between modules is gone, and the message bus will give
	// modules rights of their own.
	Directs bool   `json:"directs"`
	KeyHash string `json:"key_hash,omitempty"`
	// Env names settings from Saya's environment that its program gets,
	// beyond the usual ones, such as HF_TOKEN.
	Env []string `json:"env,omitempty"`
}

// Record is what tuning found for one model on this computer.
type Record struct {
	At      time.Time    `json:"at"`
	Goal    string       `json:"goal"`
	Before  llama.Speed  `json:"before"`
	After   llama.Speed  `json:"after"`
	Best    llama.Recipe `json:"best"`
	Trials  []Trial      `json:"trials"`
	Checks  string       `json:"checks"`            // what the answers check said
	Quality string       `json:"quality,omitempty"` // what the private suite said; see eval.go
	// Confidence says in words how sure the result is, and Spread how much
	// the rounds of the last measurement differed: 0.02 is 2%.
	Confidence string  `json:"confidence,omitempty"`
	Spread     float64 `json:"spread,omitempty"`
	Failures   int     `json:"failures,omitempty"` // tunings in a row that found nothing that works
}

// State is everything that survives a restart.
type State struct {
	Registry map[string]manifest  `json:"registry,omitempty"`
	Pins     map[string]string    `json:"pins,omitempty"`
	Schema   int                  `json:"schema"`
	Settings Settings             `json:"settings"`
	Modules  []Module             `json:"modules"`
	Servers  []Server             `json:"servers"`
	Tuned    map[string]Record    `json:"tuned"`
	Proven   map[string]bool      `json:"proven"`            // packs that answered properly here
	Engines  map[string]engineUse `json:"engines,omitempty"` // which version of each engine is in use; see updates.go
	Strata   bool                 `json:"strata"`            // Strata holds Qwen 4 on this computer
	// Unfit lists the model files that failed here, and PackFault says why Basalt
	// or Caldera does not work here. Both are kept by computer and engine version,
	// so that a new card, driver or engine gets a fresh try.
	Unfit     map[string][]Unfit `json:"unfit,omitempty"`
	PackFault map[string]string  `json:"pack_fault,omitempty"`
	// Verified holds the model files whose fingerprint was checked, by path, with
	// their size and time, so that each is read once.
	Verified map[string]string `json:"verified,omitempty"`
	// Unfinished is the known model whose first setup was interrupted.
	Unfinished string `json:"unfinished,omitempty"`
	// Pending is a large second download that waits for the user's yes; see setup.go.
	Pending *Pending `json:"pending,omitempty"`
	// Spec is what was learned about guessing ahead, by model and kind of
	// request: see spec.go. Empty until an engine says how its guesses did.
	Spec map[string]SpecChoice `json:"spec,omitempty"`
	Last string                `json:"last"` // model to load again at start
	// KeepOldCopy says that the user keeps the Saya they once downloaded; see oldcopy.go.
	KeepOldCopy bool `json:"keep_old_copy,omitempty"`
}

// firstSleep is how many idle minutes a new install waits before it unloads a
// model. Saya keeps running when its window closes, so without a limit a model
// would hold the graphics memory until the user quits Saya.
const firstSleep = 20

func firstState() State {
	return State{
		Schema:   1,
		Settings: Settings{Goal: "balanced", AutoTune: true, KeepRunning: true, SleepAfter: firstSleep, Folders: []string{}, NoImages: []string{}},
		Servers:  []Server{},
		Tuned:    map[string]Record{},
		Proven:   map[string]bool{},
		Modules: []Module{
			{ID: "manager", Name: "Manager", Role: "Plans the work", Color: "#8a6fd1", Priority: 3, Directs: true, About: "Splits a job into steps and calls the other modules in order."},
			{ID: "piya", Name: "Piya", Role: "Prompt optimizer", Color: "#2f8f83", Priority: 3, About: "Improves a prompt before it goes to another module."},
			{ID: "fyia", Name: "Fyia", Role: "Godot", Color: "#3b7dd8", Priority: 2, About: "Connects to the Godot game engine."},
			{ID: "aria", Name: "Aria", Role: "Concept art", Color: "#c9822b", Priority: 2, About: "Creates concept art."},
			{ID: "mira", Name: "Mira", Role: "Characters", Color: "#c4557f", Priority: 2, About: "Creates characters."},
			{ID: "misa", Name: "Misa", Role: "3D assets", Color: "#6c9a3a", Priority: 2, About: "Creates 3D assets."},
			{ID: "sadi", Name: "Sadi", Role: "Cutscenes", Color: "#4a97b5", Priority: 2, About: "Creates cutscenes."},
		},
	}
}

// Home is the folder where Saya keeps everything.
type Home string

// DefaultHome is the user's data folder, or SAYA_HOME.
func DefaultHome() (Home, error) {
	if h := os.Getenv("SAYA_HOME"); h != "" {
		p, err := filepath.Abs(h)
		return Home(p), err
	}
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return Home(filepath.Join(d, "saya")), nil
	}
	h, err := os.UserHomeDir()
	return Home(filepath.Join(h, ".local", "share", "saya")), err
}

func (h Home) Models() string     { return filepath.Join(string(h), "models") }
func (h Home) Engines() string    { return filepath.Join(string(h), "engines") }
func (h Home) Logs() string       { return filepath.Join(string(h), "logs") }
func (h Home) Benchmarks() string { return filepath.Join(string(h), "benchmarks") }
func (h Home) TLS() string        { return filepath.Join(string(h), "tls") }
func (h Home) file() string       { return filepath.Join(string(h), "saya.json") }
func (h Home) Lock() string       { return filepath.Join(string(h), "saya.lock") }
func (h Home) backup() string     { return filepath.Join(string(h), "saya.json.bak") }

func (h Home) load() (State, error) {
	s, _, _, err := h.open(true)
	return s, err
}

// open reads the state. A damaged file is set aside under a dated name and the
// copy that the last good write kept is used in its place; only when that copy
// fails too does Saya start afresh. note says in a sentence what happened, and
// why the error itself, for the activity list; both are empty when the file was
// fine. With keep false nothing on the disk changes.
func (h Home) open(keep bool) (s State, note string, why error, err error) {
	b, err := os.ReadFile(h.file())
	if errors.Is(err, os.ErrNotExist) {
		return firstState(), "", nil, nil
	}
	if err != nil {
		return firstState(), "", nil, err
	}
	s, why = parseState(b)
	if why == nil {
		return s, "", nil, nil
	}
	note = "Saya's settings file was damaged"
	if keep {
		// Kept for whoever wants to repair it, under a name that an earlier one does not share.
		damaged := h.file() + ".damaged-" + time.Now().Format("20060102-150405")
		if err := os.Rename(h.file(), damaged); err != nil {
			return firstState(), "", nil, err
		}
		note += " and was kept as " + filepath.Base(damaged)
	}
	if b, err := os.ReadFile(h.backup()); err == nil {
		if s, err := parseState(b); err == nil {
			if keep {
				h.write(b) // so that the next start finds it too
			}
			return s, note + ". Saya went back to the copy from the last good save, so the latest changes may be missing.", why, nil
		}
	}
	return firstState(), note + ", and no good copy was found, so Saya started afresh with its first settings.", why, nil
}

// parseState reads a state file over the first settings.
func parseState(b []byte) (State, error) {
	s := firstState()
	s.Modules = nil
	if err := json.Unmarshal(b, &s); err != nil {
		return firstState(), err
	}
	if s.Tuned == nil {
		s.Tuned = map[string]Record{}
	}
	if s.Proven == nil {
		s.Proven = map[string]bool{}
	}
	return s, nil
}

// save writes the whole file beside the old one first, so a power cut cannot damage it.
func (h Home) save(s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return h.write(b)
}

// write puts already-marshaled state down beside the old file first, so a power
// cut cannot damage it. Callers hold saveMu so two writes never interleave.
func (h Home) write(b []byte) error {
	f, err := os.CreateTemp(string(h), ".saya-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		h.keepBackup()
		err = os.Rename(f.Name(), h.file())
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	syncDir(string(h)) // so that the new name survives a power cut too
	return nil
}

// syncDir writes a folder's list of names to the drive. Some drives cannot,
// and the file itself is written either way, so a failure is not an error.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// sweep removes the half-written files that a crash left in Saya's folder:
// state, control, task board, window and project files that never got their
// real name. A minute's age leaves alone any that another start of Saya is
// writing right now.
func (h Home) sweep() {
	for _, pattern := range []string{".saya-*", ".control-*", ".work-*", ".window-*", filepath.Join("projects", ".saving-*"), filepath.Join("projects", "*", ".adding-*")} {
		names, _ := filepath.Glob(filepath.Join(string(h), pattern))
		for _, n := range names {
			if fi, err := os.Lstat(n); err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > time.Minute {
				os.Remove(n)
			}
		}
	}
}

// keepBackup makes the file about to be replaced the backup. That file parsed:
// Saya wrote it, or read it at the start. It is linked rather than copied, and
// the new file gets a new name over it, so damage to the new file cannot reach
// the backup. Where the drive has no links, the backup stays as it was.
func (h Home) keepBackup() {
	keepCopy(h.file(), filepath.Join(string(h), ".saya-backup"), h.backup())
}

// keepCopy makes file the backup: linked under the temporary name link, then
// renamed over backup, so that the backup is never half written. Where the
// drive has no links, or there is no file yet, the backup stays as it was.
func keepCopy(file, link, backup string) {
	os.Remove(link)
	if os.Link(file, link) == nil {
		if os.Rename(link, backup) != nil {
			os.Remove(link)
		}
	}
}

func newKey() (key, hash string) {
	b := make([]byte, 20)
	rand.Read(b)
	key = "saya-" + strings.ToLower(base32.StdEncoding.EncodeToString(b))
	return key, hashKey(key)
}

func hashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

var idWords = regexp.MustCompile(`[^a-z0-9]+`)

func makeID(name string) string {
	return strings.Trim(idWords.ReplaceAllString(strings.ToLower(name), "-"), "-")
}
