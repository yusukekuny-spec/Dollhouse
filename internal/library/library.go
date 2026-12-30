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
	"strconv"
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
			if err != nil || !st.Mode().IsRegular() {
				return nil
			}
			c, ok := l.seen[path]
			if !ok || laterPart.MatchString(name) || laterPack.MatchString(name) || c.size != st.Size() || c.mtime != st.ModTime().UnixNano() || c.model.Error != "" {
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
				m.ID = base + "-" + strconv.Itoa(n)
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
			if e.IsDir() || filepath.Ext(n) != ".gguf" {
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
	// The rest is only for packs.
	Engines  []string `json:"engines,omitempty"`
	NotOn    []string `json:"not_on,omitempty"` // chip families it does not run on, "gfx103"
	Repo     string   `json:"repo,omitempty"`
	Revision string   `json:"revision,omitempty"`
	Card     uint64   `json:"card_gib,omitempty"`    // the smallest card its makers name
	Weights  float64  `json:"weights_gib,omitempty"` // what it puts on a card that has the room, without the conversation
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
	Server   float64   `json:"server_gib"` // system memory that Basalt and Caldera take for themselves
	Extras   []File    `json:"extras"`
	Files    string    `json:"names"` // how its files' names begin
	Variants []Variant `json:"variants"`
	Packs    []Variant `json:"packs"` // for Basalt and Caldera
}

// RunsOn says whether a pack is made for an engine and a chip.
func (v Variant) RunsOn(engine, chip string) bool {
	return slices.Contains(v.Engines, engine) && !slices.ContainsFunc(v.NotOn, func(f string) bool { return strings.HasPrefix(chip, f) })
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

// Total is the download size without the helper files.
func (v Variant) Total() uint64 {
	var n uint64
	for _, f := range v.Files {
		n += f.Size
	}
	return n
}
