package library

import (
	"regexp"
	"testing"
)

func TestCatalogIsComplete(t *testing.T) {
	sha := regexp.MustCompile(`^[0-9a-f]{64}$`)
	rev := regexp.MustCompile(`^[0-9a-f]{40}$`)
	for _, e := range Catalog() {
		if !rev.MatchString(e.Revision) || e.Files == "" || len(e.Packs) == 0 {
			t.Errorf("%s: %q %q", e.ID, e.Revision, e.Files)
		}
		var last uint64
		for _, v := range e.Variants {
			if n := v.Files[0].Size; n <= last {
				t.Errorf("%s %s is not in order of size", e.ID, v.Name)
			} else {
				last = n
			}
		}
		for _, v := range append(e.Variants, e.Packs...) {
			for _, f := range append(v.Files, e.Extras...) {
				if !sha.MatchString(f.SHA256) || f.Size == 0 {
					t.Errorf("%s %s: %+v", e.ID, v.Name, f)
				}
			}
			if family(v.Files[0].Path[lastSlash(v.Files[0].Path):]) != e.ID {
				t.Errorf("%s is not recognised as %s", v.Files[0].Path, e.ID)
			}
		}
		for _, v := range e.Packs {
			if !rev.MatchString(v.Revision) || v.Repo == "" || v.Card == 0 || v.Weights == 0 || len(v.Engines) == 0 {
				t.Errorf("%s %s: %+v", e.ID, v.Name, v)
			}
		}
	}
}

func lastSlash(s string) int {
	for i := len(s); i > 0; i-- {
		if s[i-1] == '/' {
			return i
		}
	}
	return 0
}

// The helper that guesses ahead is downloaded but only takes memory once
// tuning picks it, so it does not push the choice to a smaller file.
func TestUnusedHelperTakesNoMemory(t *testing.T) {
	e := Entry{Base: 0, PerToken: 0, Extras: []File{{Path: "dflash-x.gguf", Size: 4 << 30}, {Path: "mmproj-x.gguf", Size: 1 << 30}}}
	v := Variant{Name: "Q4", Files: []File{{Path: "x.gguf", Size: 14 << 30}}}
	a := e.Rate(v, Room{Card: 16 << 30, RAM: 64 << 30}, 0)
	if a.Why != "It fits completely on the graphics card, which is fastest." || a.Download != 19<<30 {
		t.Errorf("%+v", a)
	}
}
