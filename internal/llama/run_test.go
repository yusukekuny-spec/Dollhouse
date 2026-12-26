package llama

import (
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
	if fault.Of(err) != fault.Tools || fault.PlainOf(err) != "The Vulkan driver is missing (install vulkan-radeon and vulkan-icd-loader)." {
		t.Errorf("%v", err)
	}
}
