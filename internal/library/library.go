// Package library finds the models on this computer and knows a few good ones to get.
package library

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"dollhouse/engine/internal/gguf"
	"dollhouse/engine/internal/pack"
)

// Model is one model file that can be run.
type Model struct {
	ID     string    `json:"id"` // what modules write as "model"
	Name   string    `json:"name"`
	Path   string    `json:"path"`
	Info   gguf.Info `json:"info"`
	Images string    `json:"images,omitempty"` // file that lets it see pictures
	Draft  string    `json:"draft,omitempty"`  // small helper model that speeds it up
	Pack   bool      `json:"pack,omitempty"`   // a .basalt file, for Basalt and Caldera instead of llama.cpp
	Runner string    `json:"runner,omitempty"` // "strata" for a model that engine keeps itself
	Family string    `json:"family,omitempty"` // the known model this is a version of
	Error  string    `json:"error,omitempty"`
}

var (
	laterPart  = regexp.MustCompile(`-(\d{5})-of-\d{5}\.gguf$`)
	laterPack  = regexp.MustCompile(`-(\d{2})\.basalt$`)
	notID      = regexp.MustCompile(`[^a-z0-9.]+`)
	helperFile = regexp.MustCompile(`(?i)^(mmproj|mtp|dflash2?|imatrix)[-_.]`)
)

type cached struct {
	size  int64
	mtime int64
	model Model
}

// Library remembers what it read, because reading a file's start takes a moment.
type Library struct{ seen map[string]cached }

// Scan lists the models in the folders. The caller must not run two at once.
func (l *Library) Scan(dirs []string) []Model {
	if l.seen == nil {
		l.seen = map[string]cached{}
	}
	out := []Model{}
	used := map[string]bool{}
	paths := map[string]bool{}
	for _, dir := range dirs {
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != dir && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			isPack := strings.EqualFold(filepath.Ext(name), ".basalt")
			if !isPack && !strings.EqualFold(filepath.Ext(name), ".gguf") || helperFile.MatchString(name) || paths[path] {
				return nil
			}
			if m := laterPack.FindStringSubmatch(name); m != nil && m[1] != "01" {
				return nil
			}
			if m := laterPart.FindStringSubmatch(name); m != nil && m[1] != "00001" {
				return nil
			}
			paths[path] = true
			st, err := os.Stat(path)
			if err != nil {
				return nil
			}
			c, ok := l.seen[path]
			if !ok || c.size != st.Size() || c.mtime != st.ModTime().UnixNano() || c.model.Error != "" {
				title := laterPart.ReplaceAllString(name, "")
				title = strings.TrimSuffix(title, filepath.Ext(name))
				m := Model{Name: strings.ReplaceAll(title, "-", " "), Path: path, ID: strings.Trim(notID.ReplaceAllString(strings.ToLower(title), "-"), "-")}
				if isPack {
					m.Pack = true
					m.ID += "-pack"
					m.Info, m.Images, err = pack.Read(path)
				} else {
					m.Info, err = gguf.Read(path)
				}
				m.Family = family(name)
				if err != nil {
					m.Error = err.Error()
				}
				c = cached{st.Size(), st.ModTime().UnixNano(), m}
				l.seen[path] = c
			}
			m := c.model
			if !isPack {
				m.Images, m.Draft = helpers(path, dir)
			}
			for base, n := m.ID, 2; used[m.ID]; n++ {
				m.ID = base + "-" + string(rune('0'+n%10))
			}
			used[m.ID] = true
			out = append(out, m)
			return nil
		})
	}
	slices.SortFunc(out, func(a, b Model) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// helpers looks for the picture and draft files beside a model, and one folder
// up when the model's parts have a folder of their own.
func helpers(path, top string) (images, draft string) {
	places := []string{filepath.Dir(path)}
	if up := filepath.Dir(places[0]); laterPart.MatchString(path) && places[0] != top && strings.HasPrefix(up, top) {
		places = append(places, up)
	}
	for _, dir := range places {
		entries, _ := os.ReadDir(dir)
		// With several unrelated models in one folder a helper cannot be matched by place alone.
		family := familyWords(filepath.Base(path))
		for _, e := range entries {
			n := strings.ToLower(e.Name())
			if filepath.Ext(n) != ".gguf" {
				continue
			}
			generic := strings.HasPrefix(n, "mmproj-f16") || strings.HasPrefix(n, "mmproj-bf16") || strings.HasPrefix(n, "mmproj-f32")
			if !generic && !strings.Contains(notID.ReplaceAllString(n, "-"), family) {
				continue
			}
			switch {
			case strings.HasPrefix(n, "mmproj") && images == "":
				images = filepath.Join(dir, e.Name())
			case strings.HasPrefix(n, "dflash") && draft == "":
				draft = filepath.Join(dir, e.Name())
			}
		}
	}
	return images, draft
}

// family says which known model a file is a version of, so that a GGUF file can
// stand in for a pack.
func family(name string) string {
	n := notID.ReplaceAllString(strings.ToLower(name), "-")
	for _, e := range Catalog() {
		if strings.HasPrefix(n, e.Files) {
			return e.ID
		}
	}
	return ""
}

// familyWords is the first two words of a file name: "muse-glimmer".
func familyWords(name string) string {
	w := strings.Split(notID.ReplaceAllString(strings.ToLower(strings.TrimSuffix(name, ".gguf")), "-"), "-")
	return strings.Join(w[:min(2, len(w))], "-")
}

// File is one file to download.
type File struct {
	Path   string `json:"path"`
	Size   uint64 `json:"size"`
	SHA256 string `json:"sha256"`
}

// Variant is one size of a model.
type Variant struct {
	Name  string `json:"name"`
	Files []File `json:"files"`
	// The rest is only for packs. The GiB are what a computer should have for it.
	Engines  []string `json:"engines,omitempty"`
	NotOn    []string `json:"not_on,omitempty"` // chip families it does not run on, "gfx103"
	Repo     string   `json:"repo,omitempty"`
	Revision string   `json:"revision,omitempty"`
	Card     uint64   `json:"card_gib,omitempty"`
	RAM      uint64   `json:"ram_gib,omitempty"`
}

// Entry is a model Saya knows how to get.
type Entry struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Maker    string    `json:"maker"`
	Repo     string    `json:"repo"`
	Revision string    `json:"revision"`
	Licence  string    `json:"licence"`
	About    string    `json:"about"`
	MoE      bool      `json:"moe"`
	PerToken uint64    `json:"kv_bytes_per_token"`
	Base     uint64    `json:"kv_base"`
	Extras   []File    `json:"extras"`
	Files    string    `json:"names"` // how its files' names begin
	Variants []Variant `json:"variants"`
	Packs    []Variant `json:"packs"` // for Basalt and Caldera
}

// RunsOn says whether a pack is made for an engine and a chip.
func (v Variant) RunsOn(engine, chip string) bool {
	return slices.Contains(v.Engines, engine) && !slices.ContainsFunc(v.NotOn, func(f string) bool { return strings.HasPrefix(chip, f) })
}

// Pack picks the best pack for an engine and a card, or nil when none suits.
// except lists the fingerprints of packs that already failed.
func (e Entry) Pack(engine, chip string, card, ram uint64, except []string) *Variant {
	var best *Variant
	for i, v := range e.Packs { // smallest first
		// A "16 GB" card reports a little less, and so does system memory.
		if v.RunsOn(engine, chip) && !slices.Contains(except, v.Files[0].SHA256) && card >= v.Card*gib*95/100 && ram >= v.RAM*gib*90/100 {
			best = &e.Packs[i]
		}
	}
	return best
}

//go:embed catalog.json
var catalogJSON []byte

// Catalog is the list of known models. Every file has a fixed fingerprint.
func Catalog() []Entry {
	var out []Entry
	if err := json.Unmarshal(catalogJSON, &out); err != nil {
		panic(err) // the file is part of the program and covered by a test
	}
	return out
}

// Advice is the size of a model that suits a computer.
type Advice struct {
	Variant  string `json:"variant"`
	Fit      string `json:"fit"` // "card", "shared", "processor" or "none"
	Why      string `json:"why"`
	Download uint64 `json:"download"`
}

const gib = 1 << 30

// Advise picks the best size for the memory there is. card and ram are in bytes.
func Advise(e Entry, card, ram uint64, context int) Advice {
	kv := e.Base + e.PerToken*uint64(context)
	extras := uint64(0)
	for _, f := range e.Extras {
		extras += f.Size
	}
	ramFree := ram - min(ram, 4*gib) // left for the system
	pick := func(fits func(weights uint64) bool) *Variant {
		var best *Variant
		for i := range e.Variants { // smallest first
			if fits(e.Variants[i].Files[0].Size) {
				best = &e.Variants[i]
			}
		}
		return best
	}
	advice := func(v *Variant, fit, why string) Advice { return Advice{v.Name, fit, why, v.Total() + extras} }
	if card >= 6*gib {
		room := card - gib // drawing the screen and working space
		full := pick(func(w uint64) bool { return w+kv+extras <= room })
		if e.MoE {
			// Experts may spill into system memory: a sharper model for a little speed.
			mixed := pick(func(w uint64) bool {
				spill := uint64(0)
				if w+kv+extras > room {
					spill = w + kv + extras - room
				}
				return spill <= w*35/100 && spill <= ramFree*7/10
			})
			if mixed != nil && (full == nil || mixed.Name != full.Name) {
				return advice(mixed, "shared", "Most of it goes on the graphics card and the rest in system memory.")
			}
		}
		if full != nil {
			return advice(full, "card", "It fits completely on the graphics card, which is fastest.")
		}
	}
	if v := pick(func(w uint64) bool { return w+kv <= ramFree*8/10+card*9/10 }); v != nil {
		return advice(v, "processor", "There is not enough graphics memory, so the processor does most of the work. Expect slow replies.")
	}
	return Advice{Fit: "none", Why: "This computer does not have enough memory for any size of this model."}
}

// Total is the download size without the helper files.
func (v Variant) Total() uint64 {
	var n uint64
	for _, f := range v.Files {
		n += f.Size
	}
	return n
}
