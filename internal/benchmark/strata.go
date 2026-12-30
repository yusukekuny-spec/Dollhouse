package benchmark

import (
	"encoding/json"
	"time"
)

// Strata is Saya's own engine. Unlike the bench programs that come with
// Basalt and Caldera, and llama.cpp's llama-bench, Strata ships no bench
// program of its own: its speed is measured by the requests Saya sends it,
// and its settings are chosen by Strata, which Saya does not tune. This
// adapter reports what can honestly be said about Strata on this computer and
// measures nothing it cannot.
type Strata struct {
	Program string // the installed strata program; "" when it is not installed
	Version string // what the program says its version is; "" when unknown
}

// Installed says whether the strata program is there to be measured.
func (s Strata) Installed() bool { return s.Program != "" }

// Measure reports Strata's state as a report. Even an installed Strata has
// no numbers to give here: the report says so plainly, so that a reader does
// not mistake silence for a measurement. Its speed belongs to the request
// path, where Saya sees what Strata really writes and how fast.
func (s Strata) Measure() Report {
	note := map[string]any{
		"measured":  false,
		"installed": s.Installed(),
		"note": "Strata ships no bench program; its speed is measured through " +
			"the requests Saya sends it, and its settings are its own.",
	}
	detail, _ := json.Marshal(note)
	return Report{
		Source: "strata",
		Engine: s.Version,
		At:     time.Now().UTC(),
		Detail: detail,
	}
}
