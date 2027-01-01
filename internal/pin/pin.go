// Package pin holds which version of each engine Saya uses, and the size and
// fingerprint of every file of it. The list in engines.json is part of the
// program; a newer list from Saya's own repository can offer a newer version,
// which Saya then tests before it uses it.
package pin

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Engine ids, as in engines.json.
const (
	Llama   = "llama"
	Basalt  = "basalt"
	Caldera = "caldera"
	Strata  = "strata"
)

// Engines are all engines, in the order Saya shows them.
var Engines = []string{Caldera, Basalt, Strata, Llama}

// Piece is one file of an installation.
type Piece struct {
	URL    string `json:"url"`
	Size   uint64 `json:"size"`
	SHA256 string `json:"sha256"`
}

// Release is one version of one engine.
type Release struct {
	Version string `json:"version"`
	// Serial orders releases: the date as a number with two more digits. The
	// versions themselves cannot be compared, because Caldera's is a commit.
	Serial uint64 `json:"serial"`
	// Files are the pieces by build (llama.cpp) or by kind of processor.
	// Caldera has none: git fetches the commit.
	Files map[string][]Piece `json:"files,omitempty"`
	// Needs is the oldest Saya that can run it, empty for any.
	Needs string `json:"needs,omitempty"`
}

// List is a whole engines.json.
type List struct {
	Schema  int                `json:"schema"`
	Engines map[string]Release `json:"engines"`
}

//go:embed engines.json
var embedded []byte

var builtIn = func() List {
	l, err := Parse(embedded)
	if err != nil {
		panic("engines.json: " + err.Error())
	}
	return l
}()

// BuiltIn is the release that this Saya was made with.
func BuiltIn(engine string) Release { return builtIn.Engines[engine] }

var (
	versions = map[string]*regexp.Regexp{
		Llama:   regexp.MustCompile(`^b\d{4,7}$`),
		Basalt:  regexp.MustCompile(`^v\d+\.\d+\.\d+$`),
		Caldera: regexp.MustCompile(`^[0-9a-f]{40}$`),
		Strata:  regexp.MustCompile(`^\d+\.\d+\.\d+$`),
	}
	// Where each engine's files may come from. A list cannot send Saya elsewhere.
	sources = map[string][]string{
		Llama:  {"https://github.com/ggml-org/llama.cpp/releases/download/", "https://files.pythonhosted.org/packages/"},
		Basalt: {"https://github.com/jesdga95/basalt/releases/download/"},
		Strata: {"https://github.com/Niko1221/Strata/releases/download/"},
	}
	groups = map[string][]string{
		Llama:  {"cuda13", "cuda12", "vulkan", "cpu", "vulkan-arm", "cpu-arm"},
		Basalt: {"amd64", "arm64"},
		Strata: {"amd64", "arm64"},
	}
	fingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)
	urlRest     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+/-]*$`)
)

// Parse reads a list and refuses one that names anything unexpected, because
// versions become folder names and the files are run.
func Parse(b []byte) (List, error) {
	var l List
	if err := json.Unmarshal(b, &l); err != nil {
		return List{}, err
	}
	if l.Schema != 1 {
		return List{}, fmt.Errorf("the list has format %d, which this Saya cannot read", l.Schema)
	}
	if len(l.Engines) == 0 {
		return List{}, errors.New("the list names no engine")
	}
	for id, r := range l.Engines {
		if err := Check(id, r); err != nil {
			return List{}, fmt.Errorf("%s: %w", id, err)
		}
	}
	return l, nil
}

// Check says what is wrong with one release, or nothing.
func Check(engine string, r Release) error {
	form, ok := versions[engine]
	switch {
	case !ok:
		return errors.New("Saya does not know this engine")
	case !form.MatchString(r.Version):
		return fmt.Errorf("%q is not a version of it", r.Version)
	case r.Serial == 0:
		return errors.New("it has no serial")
	}
	want := slices.Sorted(slices.Values(groups[engine]))
	if have := slices.Sorted(maps.Keys(r.Files)); !slices.Equal(have, want) {
		return fmt.Errorf("it has files for %v and should have them for %v", have, want)
	}
	for group, pieces := range r.Files {
		if len(pieces) == 0 {
			return fmt.Errorf("%s has no files", group)
		}
		for _, p := range pieces {
			from := slices.IndexFunc(sources[engine], func(s string) bool { return strings.HasPrefix(p.URL, s) })
			if from < 0 {
				return fmt.Errorf("%s comes from a place that is not allowed: %s", group, p.URL)
			}
			rest := strings.TrimPrefix(p.URL, sources[engine][from])
			if !urlRest.MatchString(rest) || strings.Contains(rest, "..") || strings.HasSuffix(rest, "/") {
				return fmt.Errorf("%s has an address that cannot be right: %s", group, p.URL)
			}
			if p.Size == 0 || !fingerprint.MatchString(p.SHA256) {
				return fmt.Errorf("%s has no size or fingerprint for %s", group, p.URL)
			}
		}
	}
	return nil
}

// Active is the release of each engine in use now. It is shared by everything
// that installs or starts engines; a nil Active means the built-in releases.
type Active struct {
	mu  sync.Mutex
	now map[string]Release
}

// Get is the release in use.
func (a *Active) Get(engine string) Release {
	if a != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		if r, ok := a.now[engine]; ok {
			return r
		}
	}
	return BuiltIn(engine)
}

// Set changes the release in use.
func (a *Active) Set(engine string, r Release) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.now == nil {
		a.now = map[string]Release{}
	}
	a.now[engine] = r
}

// With is a copy in which one engine has another release, for installing it
// beside the one in use.
func (a *Active) With(engine string, r Release) *Active {
	b := &Active{}
	for _, id := range Engines {
		b.Set(id, a.Get(id))
	}
	b.Set(engine, r)
	return b
}
