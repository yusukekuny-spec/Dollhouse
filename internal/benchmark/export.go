package benchmark

import (
	"fmt"
	"strconv"
	"strings"
)

// Markdown writes a report as a report a person can read: what was measured,
// on what hardware, how fast, and what the answers were worth. The tool's
// whole numbers stay in the saved JSON; this is the summary on top.
func Markdown(r Report) string {
	var b strings.Builder
	what := r.Source
	if what == "" {
		what = "measurement"
	}
	if r.Model != "" {
		fmt.Fprintf(&b, "# %s: %s\n\n", what, r.Model)
	} else {
		fmt.Fprintf(&b, "# %s\n\n", what)
	}
	if !r.At.IsZero() {
		fmt.Fprintf(&b, "- Measured: %s\n", r.At.Local().Format("2006-01-02 15:04 MST"))
	}
	if r.Engine != "" {
		fmt.Fprintf(&b, "- Engine: %s\n", r.Engine)
	}
	if h := r.Hardware; h != nil {
		var parts []string
		if h.CPU != "" {
			cpu := h.CPU
			if h.Cores > 0 {
				cpu += fmt.Sprintf(", %d cores", h.Cores)
			}
			parts = append(parts, cpu)
		}
		if h.RAMReadGBs > 0 {
			parts = append(parts, fmt.Sprintf("RAM read %s GB/s", fixed(h.RAMReadGBs, 1)))
		}
		if h.RAMTotalGiB > 0 {
			parts = append(parts, fmt.Sprintf("RAM %s GiB", fixed(h.RAMTotalGiB, 0)))
		}
		if h.DiskWriteMBs > 0 || h.DiskReadMBs > 0 {
			parts = append(parts, fmt.Sprintf("drive write %s MB/s, read %s MB/s", fixed(h.DiskWriteMBs, 0), fixed(h.DiskReadMBs, 0)))
		}
		if h.CPUInferTokS > 0 {
			parts = append(parts, fmt.Sprintf("CPU inference %s tokens/s", fixed(h.CPUInferTokS, 1)))
		}
		if h.MixedTokS > 0 {
			parts = append(parts, fmt.Sprintf("CPU and card together %s tokens/s", fixed(h.MixedTokS, 1)))
		}
		for _, g := range h.GPUs {
			gpu := g.Name
			if gpu == "" {
				gpu = "GPU"
			}
			if g.PCIe != "" {
				gpu += " PCIe " + g.PCIe
			}
			if g.H2DGBs > 0 {
				gpu += fmt.Sprintf(", host-to-device %s GB/s", fixed(g.H2DGBs, 1))
			}
			parts = append(parts, gpu)
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, "- Hardware: %s\n", strings.Join(parts, "; "))
		}
	}
	if len(r.Summary) > 0 {
		b.WriteString("\n## Speed\n\n")
		b.WriteString("| Test | What | Tokens/s | ± | Reps | Accept % |\n")
		b.WriteString("|------|------|----------|---|------|----------|\n")
		for _, s := range r.Summary {
			kind := s.Kind
			if kind == "" {
				kind = "?"
			}
			accept := ""
			if s.AcceptPct > 0 {
				accept = fixed(s.AcceptPct, 1)
			}
			reps := ""
			if s.Repetitions > 0 {
				reps = strconv.Itoa(s.Repetitions)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				s.Test, kind, fixed(s.TokensPerSec, 1), fixed(s.StdDev, 1), reps, accept)
		}
	}
	if q := r.Quality; q != nil && q.Ran {
		b.WriteString("\n## Quality\n\n")
		if q.Error != "" {
			fmt.Fprintf(&b, "- The suite did not finish: %s\n", q.Error)
		}
		if q.Smoke {
			b.WriteString("- Smoke slice\n")
		}
		if q.Conversations > 0 {
			fmt.Fprintf(&b, "- %d conversations, %d rows scored\n", q.Conversations, q.Rows)
		}
		if q.KLDMean > 0 {
			fmt.Fprintf(&b, "- KLD mean %s, median %s, p99 %s, max %s\n",
				fixed(q.KLDMean, 5), fixed(q.KLDMedian, 5), fixed(q.KLDP99, 4), fixed(q.KLDMax, 4))
		}
		if q.Top1Pct > 0 {
			fmt.Fprintf(&b, "- Same top-1 answer: %s%%\n", fixed(q.Top1Pct, 2))
		}
		if q.PPLQuery > 0 && q.PPLBase > 0 {
			fmt.Fprintf(&b, "- PPL %s against base %s (ratio %s)\n",
				fixed(q.PPLQuery, 3), fixed(q.PPLBase, 3), fixed(q.LNPPLRatio, 4))
		}
	}
	if k := r.KLD; k != nil && k.Ran {
		b.WriteString("\n## KLD gate\n\n")
		if k.Error != "" {
			fmt.Fprintf(&b, "- The gate did not finish: %s\n", k.Error)
		}
		if k.Chunks > 0 {
			fmt.Fprintf(&b, "- %d chunks of wikitext, %d rows scored\n", k.Chunks, k.Rows)
		}
		if k.KLDMean > 0 {
			fmt.Fprintf(&b, "- KLD mean %s, median %s, p99 %s, max %s\n",
				fixed(k.KLDMean, 5), fixed(k.KLDMedian, 5), fixed(k.KLDP99, 4), fixed(k.KLDMax, 4))
		}
		if k.Top1Pct > 0 {
			fmt.Fprintf(&b, "- Same top-1 answer: %s%%\n", fixed(k.Top1Pct, 2))
		}
		if k.PPL > 0 && k.BasePPL > 0 {
			fmt.Fprintf(&b, "- PPL %s against base %s (ln ratio %s)\n",
				fixed(k.PPL, 3), fixed(k.BasePPL, 3), fixed(k.LNPPLRatio, 4))
		}
	}
	return b.String()
}

// fixed formats one number the way a report reads it: whole when whole,
// otherwise to the places given, with no trailing noise.
func fixed(v float64, places int) string {
	s := strconv.FormatFloat(v, 'f', places, 64)
	if i := strings.Index(s, "."); i >= 0 { // only the fraction's zeros are spare
		s = strings.TrimRight(s, "0")
		s = strings.TrimSuffix(s, ".")
	}
	if s == "" || s == "-" {
		return "0"
	}
	return s
}
