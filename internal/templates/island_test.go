package templates

import (
	"fmt"
	"math"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

// bigRoom has the shape of a real room: 67 slots over 56 games, so some games repeat.
func bigRoom() []models.Slot {
	slots := make([]models.Slot, 67)
	for i := range slots {
		slots[i] = models.Slot{Slot: i + 1, Name: fmt.Sprintf("p%d", i+1), Game: fmt.Sprintf("Game %d", i%56)}
	}
	return slots
}

func TestLayoutBigRoom(t *testing.T) {
	a := layoutArchipelago(bigRoom())

	if len(a.Islets) != 67 {
		t.Fatalf("islets = %d, want one per slot (67)", len(a.Islets))
	}
	// blob reaches 1.1 r, so islets closer than that would touch.
	for i, p := range a.Islets {
		for _, q := range a.Islets[i+1:] {
			if d := math.Hypot(p.X-q.X, p.Y-q.Y); d < 2.2*isletR {
				t.Errorf("%s and %s overlap: centres %.1f apart", p.Label, q.Label, d)
			}
		}
		if off := math.Hypot(p.DotX-p.X, p.DotY-p.Y) + dotRadius; off > 0.8*isletR {
			t.Errorf("%s: dot reaches %.1f from the centre, past the shore", p.Label, off)
		}
		if reach := math.Hypot(p.X, p.Y) + 1.1*isletR; reach > a.Half {
			t.Errorf("%s reaches %.1f, outside the %.1f view", p.Label, reach, a.Half)
		}
	}
	if counts := ringCounts(67); len(counts) != 3 {
		t.Errorf("67 islets took %d rings, want 3: %v", len(counts), counts)
	}
}

func TestRingCountsFillEveryRing(t *testing.T) {
	for n := 1; n <= 200; n++ {
		counts := ringCounts(n)
		sum := 0
		for k, c := range counts {
			sum += c
			if c == 0 {
				t.Fatalf("n=%d: ring %d is empty: %v", n, k, counts)
			}
		}
		if sum != n {
			t.Fatalf("n=%d: rings hold %d: %v", n, sum, counts)
		}
	}
}

func TestLayoutEmptyRoom(t *testing.T) {
	if a := layoutArchipelago(nil); len(a.Islets) != 0 || a.Half <= 0 {
		t.Fatalf("empty room: %d islets, half %.1f", len(a.Islets), a.Half)
	}
}

func TestBlobIsStablePerGame(t *testing.T) {
	first, again := blob("Hollow Knight", 0, 0, 10), blob("Hollow Knight", 0, 0, 10)
	if first != again {
		t.Fatal("same game drew two different shapes")
	}
	if first == blob("Celeste", 0, 0, 10) {
		t.Fatal("two games drew the same shape")
	}
}

func TestSplitAddress(t *testing.T) {
	for in, want := range map[string][2]string{
		"archipelago.gg:51619": {"archipelago.gg", ":51619"},
		"[::1]:38281":          {"[::1]", ":38281"},
		"nohost":               {"nohost", ""},
	} {
		if h, p := splitAddress(in); h != want[0] || p != want[1] {
			t.Errorf("splitAddress(%q) = %q, %q", in, h, p)
		}
	}
}
