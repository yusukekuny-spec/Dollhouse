package llama

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
)

func TestArgumentsForHelpers(t *testing.T) {
	m := library.Model{ID: "m", Path: "/m.gguf", Draft: "/dflash-m.gguf", Images: "/mmproj-m.gguf"}
	a := Recipe{Context: 8192, Draft: "dflash2", DraftN: 8, Images: true}.Arguments(m, 9, nil)
	got := strings.Join(a, " ")
	if !strings.Contains(got, "--spec-type draft-dflash -md /dflash-m.gguf") {
		t.Errorf("the DFlash helper is not taken: %s", got)
	}
	if i := slices.Index(a, "--fit-target"); i < 0 || a[i+1] != "1024" {
		t.Errorf("the picture file is counted twice: %s", got)
	}
}

// llama-server writes the text of every answer at its debug level, so it runs
// at its normal level unless SAYA_DEBUG asks for more (review lane 5, M3).
func TestEnginesKeepNoAnswersUnlessDebugging(t *testing.T) {
	m := library.Model{ID: "m", Path: "/m.gguf"}
	if a := (Recipe{Context: 8192}).Arguments(m, 9, nil); slices.Contains(a, "-lv") || slices.Contains(a, "-v") || slices.Contains(a, "--verbose") {
		t.Errorf("llama-server writes debug messages: %s", strings.Join(a, " "))
	}
	was := Debug
	Debug = true
	defer func() { Debug = was }()
	if a := (Recipe{Context: 8192}).Arguments(m, 9, nil); !strings.Contains(strings.Join(a, " "), "-lv 4") {
		t.Errorf("SAYA_DEBUG does not turn on the debug messages: %s", strings.Join(a, " "))
	}
}

func TestUsersVulkanSettingsAreLeftOut(t *testing.T) {
	t.Setenv("GGML_VK_VISIBLE_DEVICES", "1")
	t.Setenv("LLAMA_ARG_CTX_SIZE", "4")
	for _, kv := range environment() {
		if strings.HasPrefix(kv, "GGML_VK_") || strings.HasPrefix(kv, "LLAMA_") {
			t.Errorf("passed on: %s", kv)
		}
	}
}

// A Vulkan build that finds no card is not taken as working.
func TestVulkanWithoutADriver(t *testing.T) {
	r := Runtime{Dir: t.TempDir()}
	os.MkdirAll(r.Folder("vulkan"), 0o755)
	os.WriteFile(r.Program("vulkan"), []byte("#!/bin/sh\necho 'Available devices:'\necho '  (none)'\n"), 0o755)
	_, err := r.Devices(t.Context(), "vulkan")
	if fault.Of(err) != fault.Tools || fault.PlainOf(err) != "The Vulkan driver is missing. Install your card's Vulkan driver and the Vulkan loader (on Arch and CachyOS: vulkan-radeon, vulkan-intel or nvidia-utils, plus vulkan-icd-loader; on Debian, Ubuntu and Fedora: mesa-vulkan-drivers)." {
		t.Errorf("%v", err)
	}
}

// The answer is the content the model settled on; the reasoning_content a
// thinking model emits beside it is its deliberation and is not returned,
// even when the content it settled on is empty. See the Ask return.
func TestAskFinalContentOnly(t *testing.T) {
	for _, content := range []string{"65", ""} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"choices":[{"message":{"content":%q,"reasoning_content":"65"}}],"timings":{"predicted_per_second":42}}`, content)
		}))
		reply, err := (&Process{URL: server.URL}).Ask(t.Context(), "test", 256, false)
		server.Close()
		if err != nil || reply.Text != content || reply.Speed.Write != 42 {
			t.Fatalf("unexpected reply %+v, error %v", reply, err)
		}
	}
}
