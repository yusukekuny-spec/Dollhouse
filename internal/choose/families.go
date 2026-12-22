// Package choose picks the engine for a computer and says why.
package choose

import (
	"regexp"
	"strconv"
	"strings"

	"dollhouse/engine/internal/machine"
)

// Level is how well an engine is known to work on a kind of card. It comes from
// each project's own documents, not from tests of ours.
type Level string

const (
	Reported     Level = "reported"     // the engine's project reports runs on this kind of card
	Experimental Level = "experimental" // it may work; no confirmed run was found
)

// Candidate is one engine worth trying on a kind of card.
type Candidate struct {
	Engine string
	Level  Level
	Note   string
}

// Family is a kind of card that the engines treat alike.
type Family struct {
	ID         string
	Label      string
	Candidates []Candidate // best first
}

const noTestFound = "No test of Strata on this kind of card was found."

// The order comes from the design document ("How it tunes itself"). It is only
// the starting order: later, measurements on the computer decide.
var families = map[string]Family{
	"nvidia-blackwell": {Label: "NVIDIA RTX 50 or RTX PRO Blackwell", Candidates: []Candidate{
		{"basalt", Reported, ""}, {"strata", Reported, ""}}},
	"nvidia-spark": {Label: "NVIDIA DGX Spark", Candidates: []Candidate{
		{"basalt", Reported, ""}, {"strata", Reported, ""}}},
	"nvidia-rtx": {Label: "NVIDIA RTX 20 to RTX 40 generation", Candidates: []Candidate{
		{"strata", Reported, ""}, {"rustingstrata", Reported, ""}}},
	"nvidia-volta": {Label: "NVIDIA V100 generation", Candidates: []Candidate{
		{"strata", Reported, ""}, {"rustingstrata", Reported, ""}}},
	"nvidia-pascal": {Label: "NVIDIA GTX 10 generation", Candidates: []Candidate{
		{"strata", Experimental, "Strata itself calls this generation experimental."}, {"rustingstrata", Reported, ""}}},
	"nvidia-datacenter": {Label: "NVIDIA A100, A30, L40S or H100", Candidates: []Candidate{
		{"rustingstrata", Reported, "Its tests used an older Qwen model."}, {"strata", Experimental, noTestFound}}},
	"nvidia-datacenter-new": {Label: "newer NVIDIA datacenter card", Candidates: []Candidate{
		{"strata", Experimental, "None of the five engines is confirmed on this card."}}},
	"nvidia-old": {Label: "NVIDIA card older than the GTX 10 series"},
	"amd-rx9000": {Label: "AMD RX 9000", Candidates: []Candidate{
		{"radiance", Reported, ""}, {"strata", Reported, ""}}},
	"amd-rx7000": {Label: "AMD RX 7000", Candidates: []Candidate{
		{"avalon", Reported, ""}, {"radiance", Reported, ""}, {"strata", Reported, ""}}},
	"amd-rx6000": {Label: "AMD RX 6000", Candidates: []Candidate{
		{"strata", Experimental, "Strata's own team has not tested its RX 6000 package on a real card."}, {"rustingstrata", Reported, ""}}},
	"amd-ryzen-ai-max": {Label: "AMD Ryzen AI Max", Candidates: []Candidate{
		{"strata", Reported, ""}, {"radiance", Reported, ""}}},
	"amd-mi50": {Label: "AMD MI50 or MI60", Candidates: []Candidate{
		{"radiance", Reported, "It needs its own build."}, {"strata", Reported, "It must be built from source for this card."}}},
	"amd-mi100": {Label: "AMD MI100", Candidates: []Candidate{
		{"radiance", Reported, "It needs its own build."}}},
	"amd-datacenter-new": {Label: "newer AMD datacenter card"},
	"intel-arc": {Label: "Intel Arc", Candidates: []Candidate{
		{"strata", Reported, ""}, {"rustingstrata", Reported, ""}}},
	"integrated": {Label: "graphics built into the processor"},
	"unknown":    {Label: "a card this version does not know"},
}

func init() {
	for id, f := range families {
		f.ID = id
		families[id] = f
	}
}

var amdFamilies = map[string]string{
	"gfx1200": "amd-rx9000", "gfx1201": "amd-rx9000",
	"gfx1100": "amd-rx7000", "gfx1101": "amd-rx7000", "gfx1102": "amd-rx7000",
	"gfx1030": "amd-rx6000", "gfx1031": "amd-rx6000", "gfx1032": "amd-rx6000",
	"gfx1151": "amd-ryzen-ai-max",
	"gfx906":  "amd-mi50", "gfx908": "amd-mi100",
	"gfx90a": "amd-datacenter-new", "gfx942": "amd-datacenter-new", "gfx950": "amd-datacenter-new",
}

// testedDatacenter are the datacenter cards RustingStrata lists as tested.
var testedDatacenter = regexp.MustCompile(`\b(A100|A30|L40S|H100)\b`)

// FamilyOf says what kind of card this is.
func FamilyOf(c machine.Card) Family {
	return families[familyID(c)]
}

func familyID(c machine.Card) string {
	switch c.Vendor {
	case machine.AMD:
		if id := amdFamilies[c.Arch]; id != "" {
			return id
		}
		if c.Integrated {
			return "integrated"
		}
	case machine.Intel:
		if c.Integrated {
			return "integrated"
		}
		return "intel-arc"
	case machine.NVIDIA:
		return nvidiaFamily(c)
	}
	return "unknown"
}

func nvidiaFamily(c machine.Card) string {
	if testedDatacenter.MatchString(c.Name) {
		return "nvidia-datacenter"
	}
	v := CUDA(c)
	switch {
	case v == 0:
		return "unknown"
	case v < 6:
		return "nvidia-old"
	case v < 7:
		return "nvidia-pascal"
	case v < 7.5:
		return "nvidia-volta"
	case v < 8 || v == 8.6 || v == 8.9:
		return "nvidia-rtx"
	case v == 12.1:
		return "nvidia-spark"
	case v == 12:
		return "nvidia-blackwell"
	case v < 12:
		return "nvidia-datacenter-new"
	}
	return "unknown"
}

// nvidiaNames is used only when the driver is too old to say what the chip is.
var nvidiaNames = []struct {
	name *regexp.Regexp
	cuda float64
}{
	{regexp.MustCompile(`\bGB10\b`), 12.1},
	{regexp.MustCompile(`Blackwell|\bRTX 50\d0\b`), 12},
	{regexp.MustCompile(`\bRTX 40\d0\b|Ada Generation|\bL4\b|\bL40S?\b`), 8.9},
	{regexp.MustCompile(`\bRTX 30\d0\b|\bRTX A\d{4}\b|\bA10\b|\bA40\b`), 8.6},
	{regexp.MustCompile(`\bA100\b|\bA30\b`), 8},
	{regexp.MustCompile(`\bH[128]00\b`), 9},
	{regexp.MustCompile(`\bRTX 20\d0\b|\bGTX 16\d0\b|Quadro RTX|\bT4\b`), 7.5},
	{regexp.MustCompile(`V100|TITAN V\b`), 7},
	{regexp.MustCompile(`\bGTX 10\d0\b|\bP40\b|\bP4\b`), 6.1},
	{regexp.MustCompile(`\bP100\b`), 6},
}

// CUDA is the chip generation NVIDIA calls compute capability, 0 when unknown.
func CUDA(c machine.Card) float64 {
	if s, ok := strings.CutPrefix(c.Arch, "cuda"); ok {
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			return v
		}
	}
	for _, n := range nvidiaNames {
		if n.name.MatchString(c.Name) {
			return n.cuda
		}
	}
	return 0
}
