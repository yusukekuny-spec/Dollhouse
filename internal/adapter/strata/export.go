package strata

import "dollhouse/engine/internal/pin"

// NewFor is for tests: it runs the archive with this fingerprint from release,
// on another port, instead of the real Strata.
func NewFor(release, file, sha256 string, port int) *Engine {
	return &Engine{Version: pin.BuiltIn(pin.Strata).Version, Release: release, Archives: map[string]archive{machineArch(): {file, sha256}}, Port: port}
}
