package gguf

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// file builds a GGUF file in memory.
type file struct{ b []byte }

func (f *file) u32(n uint32) { f.b = binary.LittleEndian.AppendUint32(f.b, n) }
func (f *file) u64(n uint64) { f.b = binary.LittleEndian.AppendUint64(f.b, n) }
func (f *file) str(s string) { f.u64(uint64(len(s))); f.b = append(f.b, s...) }

type tensorSpec struct {
	name   string
	offset uint64
}

// build writes a file with these text and number values and tensors, then
// weights bytes of weights.
func build(t *testing.T, texts map[string]string, numbers map[string]uint32, tensors []tensorSpec, weights int) string {
	t.Helper()
	f := &file{b: []byte("GGUF")}
	f.u32(3)
	f.u64(uint64(len(tensors)))
	f.u64(uint64(len(texts) + len(numbers)))
	for k, v := range texts {
		f.str(k)
		f.u32(8)
		f.str(v)
	}
	for k, v := range numbers {
		f.str(k)
		f.u32(4)
		f.u32(v)
	}
	for _, ts := range tensors {
		f.str(ts.name)
		f.u32(1)
		f.u64(1) // one side
		f.u32(0) // kind of number
		f.u64(ts.offset)
	}
	for len(f.b)%32 != 0 {
		f.b = append(f.b, 0)
	}
	f.b = append(f.b, make([]byte, weights)...)
	path := filepath.Join(t.TempDir(), "model.gguf")
	if err := os.WriteFile(path, f.b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadNormalFile(t *testing.T) {
	path := build(t,
		map[string]string{"general.architecture": "qwen4exp", "general.name": "Qwen 4", "tokenizer.chat_template": "{{ x }}"},
		map[string]uint32{"qwen4exp.block_count": 40, "qwen4exp.context_length": 262144, "qwen4exp.expert_count": 128},
		[]tensorSpec{{"token_embd.weight", 0}, {"blk.0.ffn_up_exps.weight", 100}, {"per_layer_token_embd.weight", 300}},
		400)
	info, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Arch != "qwen4exp" || info.Name != "Qwen 4" || info.Layers != 40 || info.ContextMax != 262144 || info.Experts != 128 {
		t.Errorf("%+v", info)
	}
	if info.ExpertBytes != 200 || info.TableBytes != 100 {
		t.Errorf("experts %d, table %d", info.ExpertBytes, info.TableBytes)
	}
}

// A large text that Saya does not use is read past, not kept.
func TestUnusedTextIsNotKept(t *testing.T) {
	big := strings.Repeat("x", 40<<20)
	path := build(t,
		map[string]string{"general.architecture": "llama", "tokenizer.chat_template": big, "tokenizer.other": big},
		nil, nil, 0)
	p, err := readPart(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.values) != 1 {
		t.Errorf("kept %d values, want only the architecture", len(p.values))
	}
}

// Kept values together may not pass maxKept.
func TestKeptTooMuchIsRefused(t *testing.T) {
	big := strings.Repeat("x", 33<<20)
	path := build(t,
		map[string]string{"general.architecture": "llama", "a.block_count": big, "b.block_count": big},
		nil, nil, 0)
	if _, err := readPart(path); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("got %v", err)
	}
}

// An offset that would wrap around when added to where the weights begin is
// refused.
func TestOverflowingOffsetIsRefused(t *testing.T) {
	path := build(t, map[string]string{"general.architecture": "llama"}, nil,
		[]tensorSpec{{"a", 0}, {"b", math.MaxUint64 - 10}}, 64)
	if _, err := Read(path); err == nil {
		t.Error("the offset was accepted")
	}
	path = build(t, map[string]string{"general.architecture": "llama"}, nil, []tensorSpec{{"a", 1000}}, 64)
	if _, err := Read(path); err == nil {
		t.Error("an offset past the end was accepted")
	}
}

func TestBadTensorRangesAndAlignment(t *testing.T) {
	for _, tc := range []struct {
		alignment uint32
		offset    uint64
	}{
		{32, 64}, // no data after the final offset
		{32, 0},  // duplicate offset
		{3, 32},  // invalid alignment
	} {
		path := build(t, map[string]string{"general.architecture": "llama"},
			map[string]uint32{"general.alignment": tc.alignment},
			[]tensorSpec{{"a", 0}, {"b", tc.offset}}, 64)
		if _, err := Read(path); err == nil {
			t.Errorf("accepted invalid layout %+v", tc)
		}
	}
}
