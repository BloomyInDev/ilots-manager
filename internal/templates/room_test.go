package templates

import (
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/services/rooms"
)

func TestSplitFiles(t *testing.T) {
	files := []rooms.File{
		{Name: "AP-01043188731678011336-P39-P39_KingdomH-19Nov2026-192820_0.6.8.zip"},
		{Name: "AP_14170306810727189339_P2_Bob.aplttp"},
		{Name: "AP_14170306810727189339_P12_Carol.apsm"},
		{Name: "AP_14170306810727189339_P12_Carol.json"},
		{Name: "readme.txt"},
	}
	perSlot, other := splitFiles(files)
	for slot, want := range map[int]int{39: 1, 2: 1, 12: 2, 1: 0} {
		if got := len(perSlot[slot]); got != want {
			t.Errorf("slot %d has %d files, want %d", slot, got, want)
		}
	}
	if len(other) != 1 || other[0].Name != "readme.txt" {
		t.Errorf("other = %v, want only readme.txt", other)
	}
}
