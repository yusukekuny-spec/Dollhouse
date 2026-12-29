package saya

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"dollhouse/engine/internal/llama"
)

func TestQualityJSON(t *testing.T) {
	if !validQualityJSON(" \n" + `{"ready": true, "count": 2}` + "\t") {
		t.Fatal("valid reordered object rejected")
	}
	for _, bad := range []string{
		`{"count":2,"ready":true,"count":2}`,
		`{"count":2,"ready":false,"re\u0061dy":true}`,
		`{"count":2.0,"ready":true}`, `{"count":2e0,"ready":true}`,
		`{"count":"2","ready":true}`, `{"count":2,"ready":1}`,
		`{"count":2,"Ready":true}`, `{"count":2,"ready":true,"extra":null}`,
		`{"count":2}`, `{"count":2,"ready":true} {}`, `{"count":2,"ready":true} junk`,
		`{"count":2,"ready":true,}`, `{"count":2,"ready":true`, `null`, "",
	} {
		if validQualityJSON(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCertifySuite(t *testing.T) {
	if !reflect.DeepEqual(qualitySuite(), qualitySuite()) {
		t.Fatal("suite changed between runs")
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		var req struct {
			Messages    []struct{ Content string }
			Temperature *float64
			IgnoreEOS   bool `json:"ignore_eos"`
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 1 || req.Temperature == nil || *req.Temperature != 0 || req.IgnoreEOS || i >= 13 {
			t.Error("unexpected certification request")
			w.WriteHeader(400)
			return
		}
		var answer string
		if i < 4 {
			answer = []string{"65", "mar", `{"ready":true,"count":2}`, "2"}[i]
		} else {
			depth := []int{230, 600, 2048}[(i-4)/3]
			before, after, found := strings.Cut(req.Messages[0].Content, "The cargo code is ")
			code, tail, end := strings.Cut(after, ".")
			filler, suffix := strings.CutSuffix(tail, " Return only the cargo code.")
			at := (i - 4) % 3 * depth / 2
			if !found || !end || !suffix || len(code) != 6 || len(strings.Fields(before)) != at || len(strings.Fields(filler)) != depth-at {
				t.Errorf("bad cargo prompt at %d", i)
			}
			answer = code
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": " \n" + answer + "\t"}}}})
	}))
	defer server.Close()
	n, err := certify(t.Context(), &llama.Process{URL: server.URL})
	if err != nil || n != certificationCases || calls.Load() != 13 {
		t.Fatalf("passed %d, calls %d, error %v", n, calls.Load(), err)
	}
}

func TestCertifyStopsAndRedacts(t *testing.T) {
	for _, status := range []int{200, 500} {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				w.Write([]byte(`{"choices":[{"message":{"content":"65"}}]}`))
				return
			}
			w.WriteHeader(status)
			w.Write([]byte(`{"error":{"message":"private"},"choices":[{"message":{"content":"MAR","reasoning_content":"private"}}]}`))
		}))
		n, err := certify(t.Context(), &llama.Process{URL: server.URL})
		server.Close()
		if n != 1 || calls.Load() != 2 || err == nil || !strings.Contains(err.Error(), "spanish") || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "MAR") || errors.Is(err, errWrong) != (status == 200) {
			t.Errorf("status %d: unexpected result or unredacted error", status)
		}
	}
}
