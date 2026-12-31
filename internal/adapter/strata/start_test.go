package strata

import (
	"os"
	"path/filepath"
	"testing"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/fault"
)

// startWith runs Start against a stand-in Strata that says one line and ends.
func startWith(t *testing.T, said string) error {
	t.Helper()
	p := adapter.Paths{Engines: t.TempDir(), Models: t.TempDir(), State: t.TempDir()}
	e := New()
	bin := e.program(p)
	os.MkdirAll(filepath.Dir(bin), 0o755)
	script := "#!/bin/sh\necho \"" + said + "\" >&2\nexit 6\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := e.Start(t.Context(), p, adapter.Config{Model: "Compact", Context: 8192, Vendor: "amd"}, "", "k", os.Stderr)
	return err
}

// Strata's first start downloads the model (28 to 38 GB). When that download
// fails, Strata says so in its own words. Such a failure is a network or file
// problem that the next try may not have, not Strata failing to run here
// (L1-M2). The messages are typical of Python download code; Strata's exact
// wording could not be checked.
func TestStrataDownloadFailuresAreNotEngineFaults(t *testing.T) {
	for said, want := range map[string]fault.Cause{
		"strata: download failed: HTTPSConnectionPool(host='huggingface.co', port=443): Read timed out. (read timeout=30)": fault.Network,
		"strata: model download interrupted: IncompleteRead(1048576 bytes read, 2097152 more expected)":                    fault.Network,
		"strata: HTTP Error 503: Service Unavailable while fetching Qwen4-35B-A3B-Strata":                                  fault.Network,
		"strata: <urlopen error [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed>":                               fault.Network,
		"strata: checksum mismatch for model.safetensors, the download is corrupt":                                         fault.Fingerprint,
	} {
		if got := fault.Of(startWith(t, said)); got != want {
			t.Errorf("%q is taken as %q, want %q", said, got, want)
		}
	}
}

// A Strata that stops for any other reason is still an engine fault.
func TestStrataCrashesAreEngineFaults(t *testing.T) {
	for _, said := range []string{
		"strata: Segmentation fault (core dumped)",
		"strata: error while loading shared libraries: libssl.so.3: cannot open shared object file",
		"strata: no engine for this card",
	} {
		if got := fault.Of(startWith(t, said)); got != fault.Engine {
			t.Errorf("%q is taken as %q, want an engine fault", said, got)
		}
	}
}
