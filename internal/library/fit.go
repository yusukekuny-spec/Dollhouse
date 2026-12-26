package library

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// How well a model runs on a computer.
const (
	Good = "good"
	Slow = "slow"
	None = "none" // it does not fit at all
)

// Advice is a size of a model, and how well it runs on a computer.
type Advice struct {
	Variant  string `json:"variant"` // empty when no size fits
	Fit      string `json:"fit"`
	Why      string `json:"why"`
	Download uint64 `json:"download"`
}

// Room is the memory of a computer in bytes. Shared means that the card uses
// the system memory instead of its own.
type Room struct {
	Card, RAM uint64
	Shared    bool
}

const (
	gib = 1 << 30

	systemGiB    = 4.0   // left for Linux and other programs
	llamaGiB     = 2.0   // what llama.cpp itself keeps in system memory
	cardSpareGiB = 1.0   // drawing the screen, and llama.cpp's working space
	packSpareGiB = 0.5   // the same for Basalt and Caldera
	packPerToken = 12000 // their conversation memory, 8-bit

	// Whatever is not on the card is read from system memory for every word, at
	// about 40 GB per second on an ordinary computer. Of a model with experts
	// only about a tenth is read each time. These limits are estimates: the
	// first is about 30 words per second, the second about 20.
	aimGiB     = 1.3
	mostGiB    = 2.0
	expertPart = 0.1
)

// packRAM is the system memory in GiB that a pack needs beside a card.
func (e Entry) packRAM(v Variant, r Room, context int) float64 {
	need := v.Weights + float64(context)*packPerToken/gib + packSpareGiB
	if r.Shared {
		return need + e.Server + systemGiB
	}
	return max(0, need-float64(r.Card)/gib) + e.Server + systemGiB
}

// RatePack judges one pack.
func (e Entry) RatePack(v Variant, r Room, context int) Advice {
	a := Advice{Variant: v.Name, Fit: Good, Download: v.Total()}
	card, ram, need := float64(r.Card)/gib, float64(r.RAM)/gib, e.packRAM(v, r, context)
	switch {
	case card < float64(v.Card)*0.95: // a "16 GB" card reports a little less
		a.Fit, a.Why = None, fmt.Sprintf("It is made for graphics cards with %d GB or more, and this one has %.0f GB.", v.Card, card)
	case need > ram:
		a.Fit, a.Why = None, tooBig(need, ram)
	case r.Shared || need <= e.Server+systemGiB:
		a.Why = "It fits completely on the graphics card, which is fastest."
	default:
		a.Why = "Most of it goes on the graphics card and the rest in system memory."
	}
	return a
}

// Pack picks the best pack for an engine and a chip, or nil when none fits.
// except lists the fingerprints of packs that already failed.
func (e Entry) Pack(engine, chip string, r Room, context int, except []string) *Variant {
	var best *Variant
	for i, v := range e.Packs { // smallest first
		if v.RunsOn(engine, chip) && !slices.Contains(except, v.Files[0].SHA256) && e.RatePack(v, r, context).Fit == Good {
			best = &e.Packs[i]
		}
	}
	return best
}

func tooBig(need, have float64) string {
	return fmt.Sprintf("It needs about %.0f GB of system memory and this computer has %.0f GB.", need, have)
}

// Rate judges one GGUF file, run by llama.cpp. The word table is a file of its
// own that stays on the drive.
func (e Entry) Rate(v Variant, r Room, context int) Advice {
	a, _ := e.rate(v, r, context)
	return a
}

// rate also says how many GiB are read from system memory for each word.
func (e Entry) rate(v Variant, r Room, context int) (Advice, float64) {
	extras, loaded := uint64(0), uint64(0)
	for _, f := range e.Extras {
		extras += f.Size
		// The helper model that guesses ahead is only loaded when tuning picks it,
		// so only the picture file, which is on from the start, takes memory.
		if !strings.HasPrefix(strings.ToLower(filepath.Base(f.Path)), "dflash") && !strings.HasPrefix(strings.ToLower(filepath.Base(f.Path)), "mtp") {
			loaded += f.Size
		}
	}
	a := Advice{Variant: v.Name, Fit: Good, Download: v.Total() + extras}
	need := float64(v.Files[0].Size+loaded+e.Base+e.PerToken*uint64(context)) / gib
	card, ram := float64(r.Card)/gib, float64(r.RAM)/gib
	useful := card >= 5.5 // a smaller one holds too little to matter
	if !useful {
		card = 0
	}
	rest := max(0, need-max(0, card-cardSpareGiB))
	inRAM := rest + llamaGiB + systemGiB
	if r.Shared {
		rest, inRAM = 0, need+llamaGiB+systemGiB
	}
	read := rest
	if e.MoE {
		read *= expertPart
	}
	switch {
	case inRAM > ram:
		a.Fit, a.Why = None, tooBig(inRAM, ram)
	case !useful:
		a.Fit, a.Why = Slow, "Without a graphics card that Saya can use, the processor does all the work, so replies come slowly."
	case rest == 0:
		a.Why = "It fits completely on the graphics card, which is fastest."
	case read > mostGiB:
		a.Fit, a.Why = Slow, fmt.Sprintf("It needs about %.0f GB on the graphics card and this one has %.0f GB. The processor does the rest, so replies come slowly.", need+cardSpareGiB, card)
	case rest > need/2:
		a.Why = "Part of it goes on the graphics card and the rest in system memory."
	default:
		a.Why = "Most of it goes on the graphics card and the rest in system memory."
	}
	return a, read
}

// Advise picks the GGUF file for a computer: the largest that is quick, or
// else the quickest, which is the smallest.
func (e Entry) Advise(r Room, context int) Advice {
	best := Advice{Fit: None}
	for _, v := range e.Variants { // smallest first
		a, read := e.rate(v, r, context)
		switch {
		case a.Fit == None:
			if best.Variant == "" {
				return Advice{Fit: None, Why: "Even the smallest version is too big. " + a.Why}
			}
			return best
		case best.Variant == "" || read <= aimGiB:
			best = a
		}
	}
	return best
}
