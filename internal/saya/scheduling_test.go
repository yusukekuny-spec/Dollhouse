package saya

import (
	"context"
	"slices"
	"testing"
	"time"

	"dollhouse/engine/internal/llama"
)

func TestLeasePlanBestFit(t *testing.T) {
	e := Engine{devices: []llama.Device{
		{ID: "gpu0", Total: 8192, Free: 6000},
		{ID: "gpu1", Total: 8192, Free: 3000 + cardSpare},
	}}
	if p := e.planLeaseLocked(3000, 0); p == nil || p.card != 1 || p.extraGPU != 0 || len(p.victims) != 0 {
		t.Fatalf("expected exact fit on second card, got %+v", p)
	}
}

func TestLeaseCancellation(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if l, err := e.Lease(ctx, "aria", 100, 0, 0); err != context.Canceled || l != nil {
		t.Fatalf("lease %v, error %v", l, err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.leases) != 0 {
		t.Fatal("canceled request reserved memory")
	}
}

func TestLeasePlanImpossiblePromises(t *testing.T) {
	e := Engine{
		devices: []llama.Device{{ID: "gpu0", Total: 8192, Free: 4096}},
		leases:  []*lease{{Card: 0, VRAM: 4096, RAM: 4096}},
		running: map[string]*running{"a": {state: "ready", cards: map[string]int{"gpu0": 4096}, host: 4096}},
	}
	e.computer.Memory.Total = 8192 << 20
	for _, req := range [][2]int{{4096 - cardSpare, 0}, {0, 2048}} {
		v, r := req[0], req[1]
		if p := e.planLeaseLocked(v, r); p == nil || len(p.victims) != 1 {
			t.Fatalf("boundary %v should fit after eviction: %+v", req, p)
		}
		if v > 0 {
			v++
		} else {
			r++
		}
		if p := e.planLeaseLocked(v, r); p != nil {
			t.Fatalf("overcommitted beyond %v: %+v", req, p)
		}
	}
}

func TestLeasePlanReloadCostAndCancellation(t *testing.T) {
	e := Engine{devices: []llama.Device{{ID: "gpu0", Total: 8192, Free: cardSpare}}, running: make(map[string]*running)}
	add := func(id string, size int, cost time.Duration) *running {
		r := &running{id: id, state: "ready", cards: map[string]int{"gpu0": size}, reload: cost}
		e.running[id] = r
		return r
	}
	slow := add("slow", 3000, 10*time.Second)
	a := add("a", 1500, time.Second)
	b := add("b", 1500, 2*time.Second)
	if p := e.planLeaseLocked(3000, 0); p == nil || !slices.Equal(p.victims, []*running{a, b}) || p.reload != 3*time.Second {
		t.Fatalf("expected two cheap reloads: %+v", p)
	}
	a.busy = 1
	if p := e.planLeaseLocked(3000, 0); p == nil || !slices.Equal(p.victims, []*running{slow}) || p.busy != 0 {
		t.Fatalf("expected idle victim to avoid cancellation: %+v", p)
	}
}
