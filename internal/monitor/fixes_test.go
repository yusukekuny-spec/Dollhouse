package monitor

import (
	"testing"
	"testing/fstest"
)

// Cards come in node order, card2 before card10, and a card whose kernel
// gives only power1_input still reports its draw.
func TestCardsInNodeOrderWithEitherPowerFile(t *testing.T) {
	sys := fstest.MapFS{
		"sys/class/drm/card10/device/gpu_busy_percent":           {Data: []byte("1\n")},
		"sys/class/drm/card10/device/hwmon/hwmon0/power1_input":  {Data: []byte("150000000\n")},
		"sys/class/drm/card2/device/gpu_busy_percent":            {Data: []byte("2\n")},
		"sys/class/drm/card2/device/hwmon/hwmon1/power1_average": {Data: []byte("90000000\n")},
	}
	cards := Cards(sys)
	if len(cards) != 2 || cards[0].Name != "card2" || cards[1].Name != "card10" {
		t.Fatalf("cards are not in node order: %+v", cards)
	}
	if cards[0].PowerW != 90 || cards[1].PowerW != 150 {
		t.Errorf("power = %v and %v, want 90 and 150", cards[0].PowerW, cards[1].PowerW)
	}
}
