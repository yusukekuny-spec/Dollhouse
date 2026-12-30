// Package benchmark measures how fast the engines run on this computer and
// keeps the results in one shape, whatever measured them: the bench program
// that comes with Basalt and Caldera, llama.cpp's llama-bench, or Saya's own
// trials. Reports can be saved as profiles and compared.
package benchmark

import (
	"encoding/json"
	"time"
)

// What was measured. A decode test writes answers; a prefill test reads a
// prompt of a given depth.
const (
	Decode  = "decode"
	Prefill = "prefill"
)

// Hardware is what the machine is made of and how fast its memory moves.
// Zero and empty mean "not measured", never "none": only a measurement can
// say how fast the memory really is.
type Hardware struct {
	CPU         string        `json:"cpu,omitempty"`
	Cores       int           `json:"cores,omitempty"`
	RAMTotalGiB float64       `json:"ram_total_gib,omitempty"`
	RAMReadGBs  float64       `json:"ram_read_gbps,omitempty"`
	GPUs        []GPUHardware `json:"gpus,omitempty"`
	// What the computer's own drive and processor do, measured by Saya
	// itself when it could; zero stays "not measured".
	DiskWriteMBs float64 `json:"disk_write_mbs,omitempty"`  // writing to the drive the models live on
	DiskReadMBs  float64 `json:"disk_read_mbs,omitempty"`   // reading it back
	CPUInferTokS float64 `json:"cpu_infer_tok_s,omitempty"` // inference on the CPU alone
	MixedTokS    float64 `json:"mixed_tok_s,omitempty"`     // CPU and card inferring at the same time
}

// GPUHardware is one graphics card as the memory around it sees it. PCIe is
// the link the card is plugged into, and H2DGBs is the pinned host-to-device
// copy speed the bench program measured.
type GPUHardware struct {
	Name   string  `json:"name,omitempty"`
	PCIe   string  `json:"pcie,omitempty"` // for example "4.0 x16"
	H2DGBs float64 `json:"h2d_gbps,omitempty"`
}

// Report is one benchmark run in one shape. Detail keeps the tool's own
// numbers whole, so nothing measured is ever thrown away.
type Report struct {
	At       time.Time       `json:"at"`
	Source   string          `json:"source"` // "caldera-bench", "llama-bench", "tuning", "strata"
	Engine   string          `json:"engine,omitempty"`
	Model    string          `json:"model"`
	Hardware *Hardware       `json:"hardware,omitempty"`
	Summary  []Summary       `json:"summary,omitempty"`
	Results  []Result        `json:"results,omitempty"`
	Quality  *Quality        `json:"quality,omitempty"` // the answer-quality suite, when it ran
	KLD      *KLDGate        `json:"kld,omitempty"`     // the wikitext KLD gate, when it ran
	Detail   json.RawMessage `json:"detail,omitempty"`
}

// Summary is one test: its mean speed and how much the repetitions differed.
// AcceptPct and DraftLen are only set when the engine guesses ahead.
type Summary struct {
	Test         string  `json:"test"`
	Kind         string  `json:"kind"`
	TokensPerSec float64 `json:"tokens_per_sec"`
	StdDev       float64 `json:"stddev,omitempty"`
	Repetitions  int     `json:"repetitions,omitempty"`
	AcceptPct    float64 `json:"accept_pct,omitempty"`
	DraftLen     float64 `json:"draft_len,omitempty"`
}

// Result is one measurement of one test. Millis is the wall time of the
// measurement; Depth is how much context a prefill test read before its body.
type Result struct {
	Repetition    int     `json:"repetition,omitempty"`
	Test          string  `json:"test"`
	Kind          string  `json:"kind"`
	TokensPerSec  float64 `json:"tokens_per_sec"`
	Tokens        int     `json:"tokens,omitempty"`
	Millis        float64 `json:"millis,omitempty"`
	Depth         int     `json:"depth,omitempty"`
	FirstTokenSec float64 `json:"first_token_sec,omitempty"`
	Drafted       int     `json:"drafted,omitempty"`
	Accepted      int     `json:"accepted,omitempty"`
	AcceptPct     float64 `json:"accept_pct,omitempty"`
}

// Kind says whether a test name is about reading or writing. The tools name
// their tests "conv", "struct", "pp16384", "tg128@4096" and the like.
func Kind(test string) string {
	if len(test) >= 2 && (test[:2] == "pp" || test[:2] == "tg") {
		if test[:2] == "pp" {
			return Prefill
		}
		return Decode
	}
	switch test {
	case "conv", "struct", "prose", "grammar":
		return Decode
	}
	return ""
}
