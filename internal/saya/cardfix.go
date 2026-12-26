package saya

import (
	"strings"

	"dollhouse/engine/internal/machine"
)

// What the user can do about a card that Saya cannot use yet. The window shows
// these in place of the model choice, so that a fixable card never leads to a
// slow setup on the processor.
const (
	fixGroups = "groups" // the user may not open the card: join the render and video groups
	fixAMD    = "amdgpu" // AMD's driver is not loaded
	fixNVIDIA = "nvidia" // NVIDIA's own driver is missing or does not answer
)

// cardFix names the known fix for a card's problem, or "" when there is none.
// A card set aside for a virtual machine is the user's choice, so it has none.
func cardFix(c machine.Card) string {
	p := c.Problem
	switch {
	case p == "" || strings.Contains(p, "vfio-pci"):
		return ""
	case strings.Contains(p, "/dev/kfd"):
		return fixGroups
	case c.Vendor == machine.AMD && strings.Contains(p, "amdgpu driver is not loaded"):
		return fixAMD
	case c.Vendor == machine.NVIDIA:
		return fixNVIDIA
	}
	return ""
}
