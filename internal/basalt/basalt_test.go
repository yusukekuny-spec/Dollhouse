package basalt

import (
	"strings"
	"testing"

	"dollhouse/engine/internal/gguf"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

func TestArguments(t *testing.T) {
	m := library.Model{ID: "q", Path: "/m/q.basalt", Images: "/m/q.basalt", Info: gguf.Info{Arch: "qwen4exp"}}
	for name, c := range map[string]struct {
		rec     llama.Recipe
		reserve int
		want    []string
		not     string
	}{
		"plain":        {llama.Recipe{Context: 65536, Slots: 2, Images: true}, 0, []string{"--max-context 65536", "--max-running 2", "--kv int8", "--vision dynamic"}, "--vram-reserve-mib"},
		"lent memory":  {llama.Recipe{Context: 8192, Slots: 1}, 6000, []string{"--vram-reserve-mib 7024"}, "--max-running"},
		"no guessing":  {llama.Recipe{Context: 8192, Draft: "off"}, 0, []string{"--spec 0"}, "--drafter"},
		"helper model": {llama.Recipe{Context: 8192, Draft: "dflash2", DraftN: 12}, 0, []string{"--drafter dflash2", "--spec 12"}, "--vision"},
	} {
		got := strings.Join(Arguments(c.rec, m, 9000, 1, c.reserve, "/k"), " ")
		for _, w := range append(c.want, "serve --model /m/q.basalt", "--gpu 1", "--port 9000", "--api-key-file /k") {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in %s", name, w, got)
			}
		}
		if strings.Contains(got, c.not) {
			t.Errorf("%s: %q in %s", name, c.not, got)
		}
	}
}

func TestVerdict(t *testing.T) {
	if err := verdict([]byte(`{"checks":[{"id":"gpu","status":"ok"},{"id":"port","status":"fail","message":"taken"}]}`), nil); err != nil {
		t.Error(err)
	}
	if err := verdict([]byte(`{"checks":[{"id":"cublas","status":"fail","message":"cuBLAS 13 did not load"}]}`), nil); err == nil || !strings.Contains(err.Error(), "cuBLAS") {
		t.Error(err)
	}
	if verdict([]byte("Segmentation fault"), nil) == nil {
		t.Error("nonsense was accepted")
	}
}
