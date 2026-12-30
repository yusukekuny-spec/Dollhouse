package benchmark

import (
	"strings"
	"testing"
	"time"
)

func TestMarkdownTellsTheWholeStory(t *testing.T) {
	r := Report{
		At:     time.Date(2026, 12, 29, 3, 0, 0, 0, time.UTC),
		Source: "caldera-bench",
		Model:  "Qwen4-35B-A3B-NVFP4.caldera",
		Engine: "--model q.caldera --threads 16",
		Hardware: &Hardware{
			CPU: "AMD Ryzen 9 5950X", Cores: 16, RAMReadGBs: 45.9,
			GPUs: []GPUHardware{{Name: "AMD Radeon RX 7900 XTX", PCIe: "4.0 x16", H2DGBs: 28.4}},
		},
		Summary: []Summary{
			{Test: "conv", Kind: Decode, TokensPerSec: 158.2, StdDev: 3.1, Repetitions: 3, AcceptPct: 61.5},
			{Test: "pp16384", Kind: Prefill, TokensPerSec: 3891.2},
		},
		Quality: &Quality{Ran: true, Conversations: 8, Rows: 40, KLDMean: 0.01234,
			KLDMedian: 0.009, KLDP99: 0.05, KLDMax: 0.11, Top1Pct: 98.2,
			PPLQuery: 4.12, PPLBase: 4.10, LNPPLRatio: 0.0048},
	}
	got := Markdown(r)
	for _, want := range []string{
		"# caldera-bench: Qwen4-35B-A3B-NVFP4.caldera",
		"Measured:",
		"Engine: --model q.caldera --threads 16",
		"AMD Ryzen 9 5950X, 16 cores",
		"RAM read 45.9 GB/s",
		"AMD Radeon RX 7900 XTX PCIe 4.0 x16, host-to-device 28.4 GB/s",
		"| conv | decode | 158.2 | 3.1 | 3 | 61.5 |",
		"| pp16384 | prefill | 3891.2 | 0 |  |  |",
		"KLD mean 0.01234, median 0.009, p99 0.05, max 0.11",
		"Same top-1 answer: 98.2%",
		"PPL 4.12 against base 4.1 (ratio 0.0048)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report is missing %q:\n%s", want, got)
		}
	}
}

func TestMarkdownWithoutExtras(t *testing.T) {
	r := Report{Source: "llama-bench", Summary: []Summary{{Test: "tg128", Kind: Decode, TokensPerSec: 158}}}
	got := Markdown(r)
	if !strings.Contains(got, "# llama-bench\n") {
		t.Errorf("the head is wrong:\n%s", got)
	}
	if strings.Contains(got, "Quality") || strings.Contains(got, "Hardware") {
		t.Errorf("nothing should be invented:\n%s", got)
	}
}

func TestMarkdownTellsTheKLDGate(t *testing.T) {
	r := Report{
		Source:   "caldera-bench",
		Model:    "q.caldera",
		Hardware: &Hardware{DiskWriteMBs: 3200, DiskReadMBs: 5100, CPUInferTokS: 12.5, MixedTokS: 170},
		KLD: &KLDGate{Ran: true, Chunks: 8, Rows: 200, KLDMean: 0.021, KLDMedian: 0.014,
			KLDP99: 0.09, KLDMax: 0.2, Top1Pct: 97.5, PPL: 4.15, BasePPL: 4.10, LNPPLRatio: 0.0121},
	}
	got := Markdown(r)
	for _, want := range []string{
		"drive write 3200 MB/s, read 5100 MB/s",
		"CPU inference 12.5 tokens/s",
		"CPU and card together 170 tokens/s",
		"## KLD gate",
		"8 chunks of wikitext, 200 rows scored",
		"KLD mean 0.021, median 0.014, p99 0.09, max 0.2",
		"Same top-1 answer: 97.5%",
		"PPL 4.15 against base 4.1 (ln ratio 0.0121)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report is missing %q:\n%s", want, got)
		}
	}
}

func TestFixed(t *testing.T) {
	cases := []struct {
		v    float64
		p    int
		want string
	}{{158.0, 1, "158"}, {158.26, 1, "158.3"}, {0.01234, 5, "0.01234"}, {0, 1, "0"}, {-0.5, 2, "-0.5"},
		{100, 1, "100"}, {3200, 0, "3200"}, {2000, 2, "2000"}, {10, 3, "10"}}
	for _, c := range cases {
		if got := fixed(c.v, c.p); got != c.want {
			t.Errorf("fixed(%v, %d) = %q, want %q", c.v, c.p, got, c.want)
		}
	}
}
