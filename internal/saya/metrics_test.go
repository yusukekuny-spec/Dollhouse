package saya

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMetricsSensors(t *testing.T) {
	root := t.TempDir()
	for path, value := range map[string]string{
		"card1/device/mem_info_vram_used":          "0\n",
		"card1/device/mem_info_vram_total":         "1024",
		"card1/device/gpu_busy_percent":            "100",
		"card1/device/hwmon/hwmon3/temp1_input":    "45000",
		"card1/device/hwmon/hwmon3/power1_average": "12000000",
		"card2/device/gpu_busy_percent":            "101",
		"card2/device/mem_info_vram_used":          "-1",
		"card2/device/hwmon/hwmon0/temp1_input":    "bad",
		"card2/device/hwmon/hwmon0/power1_input":   "10",
		"card2-HDMI/device/gpu_busy_percent":       "1",
		"card3/device/gpu_busy_percent":            "bad",
	} {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := json.Marshal(sampleGPUs(root))
	if string(b) != `[{"card":"card1","vram_used_bytes":0,"vram_total_bytes":1024,"busy_percent":100,"temperature_millicelsius":45000,"power_microwatts":12000000},{"card":"card2","power_microwatts":10}]` {
		t.Fatal(string(b))
	}
}

func TestMetricsPass(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	m, _ := e.module("aria")
	for body, status := range map[string]int{`{"stream":true,"messages":[{"role":"user","content":"private-prompt"}]}`: 200, `bad`: 400} {
		w := httptest.NewRecorder()
		e.pass(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)), m)
		if w.Code != status {
			t.Fatal(w.Code, w.Body)
		}
	}
	h := e.ForUser(func() {})
	for origin, status := range map[string]int{"http://other": 403, "": 200} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://localhost/api/metrics", nil)
		r.Header.Set("Origin", origin)
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(w.Code)
		}
		if status == 403 {
			continue
		}
		var result struct{ Requests requestMetrics }
		if strings.Contains(w.Body.String(), "private-prompt") || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal("invalid or private response")
		}
		a := result.Requests
		if a.Completed != 2 || a.Failures != 1 || a.Latency.Count != 2 || a.Wait.Count != 1 || a.First.Count != 1 || a.First.Mean <= 0 || a.First.Max > a.Latency.Max {
			t.Fatalf("%+v", a)
		}
	}
}

func TestMetricsIsolation(t *testing.T) {
	var a, b Engine
	for i := 1; i <= 1000; i++ {
		a.recordRequest(time.Duration(i)*time.Millisecond, 0, -1, true)
	}
	if a.metrics.Latency != (timing{1000, 500.5, 1000}) || a.metrics.First.Count != 0 || b.metrics.Completed != 0 {
		t.Fatal(a.metrics, b.metrics)
	}
}
