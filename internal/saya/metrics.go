package saya

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Running means keep storage constant even for long-lived engines.
type timing struct {
	Count uint64  `json:"count"`
	Mean  float64 `json:"mean_ms"`
	Max   float64 `json:"max_ms"`
}

func (t *timing) add(d time.Duration) {
	if d < 0 {
		return
	} // phase never reached
	ms := float64(d) / float64(time.Millisecond)
	t.Count++
	t.Mean += (ms - t.Mean) / float64(t.Count)
	t.Max = max(t.Max, ms)
}

type requestMetrics struct {
	Completed uint64 `json:"completed"`
	Failures  uint64 `json:"failures"`
	Latency   timing `json:"latency"`
	Wait      timing `json:"wait"`
	First     timing `json:"stream_first_body"`
}

func (e *Engine) recordRequest(latency, wait, first time.Duration, success bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := &e.metrics
	m.Completed++
	if !success {
		m.Failures++
	}
	m.Latency.add(latency)
	m.Wait.add(wait)
	m.First.add(first)
}

type gpuSample struct {
	Card        string `json:"card"`
	Used        *int64 `json:"vram_used_bytes,omitempty"`
	Total       *int64 `json:"vram_total_bytes,omitempty"`
	Busy        *int64 `json:"busy_percent,omitempty"`
	Temperature *int64 `json:"temperature_millicelsius,omitempty"`
	Power       *int64 `json:"power_microwatts,omitempty"`
}

func sensor(dir, name string, limit int64) *int64 {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || v < 0 || (limit > 0 && v > limit) {
		return nil
	}
	return &v
}

func sampleGPUs(root string) []gpuSample {
	samples := []gpuSample{}
	cards, _ := filepath.Glob(filepath.Join(root, "card[0-9]*"))
	for _, card := range cards {
		name := filepath.Base(card)
		if _, err := strconv.ParseUint(name[4:], 10, 32); err != nil {
			continue
		}
		dev := filepath.Join(card, "device")
		g := gpuSample{Card: name, Used: sensor(dev, "mem_info_vram_used", 0), Total: sensor(dev, "mem_info_vram_total", 0), Busy: sensor(dev, "gpu_busy_percent", 100)}
		if g.Total != nil && *g.Total == 0 {
			g.Total = nil
		}
		if g.Total != nil && g.Used != nil && *g.Used > *g.Total {
			g.Used = nil
		}
		monitors, _ := filepath.Glob(filepath.Join(dev, "hwmon", "hwmon*"))
		for _, dir := range monitors {
			if g.Temperature == nil {
				g.Temperature = sensor(dir, "temp1_input", 200000)
			}
			if g.Power == nil {
				g.Power = sensor(dir, "power1_average", 0)
			}
			if g.Power == nil {
				g.Power = sensor(dir, "power1_input", 0)
			}
		}
		if g.Used != nil || g.Total != nil || g.Busy != nil || g.Temperature != nil || g.Power != nil {
			samples = append(samples, g)
		}
	}
	return samples
}

func (e *Engine) serveMetrics(w http.ResponseWriter, _ *http.Request) {
	gpus := []gpuSample{}
	if runtime.GOOS == "linux" {
		gpus = sampleGPUs("/sys/class/drm")
	}
	e.mu.Lock()
	requests := e.metrics
	e.mu.Unlock()
	reply(w, http.StatusOK, map[string]any{"gpus": gpus, "requests": requests})
}
