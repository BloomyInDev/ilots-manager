package tracker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/services/apexport"
)

// fakeRooms serves the 2-player ChecksFinder fixture: Alice checked a few locations and hinted
// one, Bob reached his goal, which released all of his.
type fakeRooms struct {
	md       apexport.Multidata
	save     string
	requests int
}

func (f *fakeRooms) Multidata(context.Context, string) (apexport.Multidata, error) { return f.md, nil }
func (f *fakeRooms) SavePath(string) string                                        { return f.save }
func (f *fakeRooms) RequestSave(string) bool                                       { f.requests++; return true }

func testService(t *testing.T) (*Service, *fakeRooms) {
	t.Helper()
	ex := apexport.Exporter{Python: "../../../third_party/.venv/bin/python", Archipelago: "../../../third_party/archipelago"}
	if _, err := os.Stat(ex.Python); err != nil {
		t.Skip("no Archipelago venv; run make archipelago")
	}
	md, err := ex.Multidata(context.Background(), "../apexport/testdata/checksfinder-2p.zip")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../apexport/testdata/checksfinder-2p.apsave")
	if err != nil {
		t.Fatal(err)
	}
	save := filepath.Join(t.TempDir(), "seed.apsave")
	if err := os.WriteFile(save, data, 0o600); err != nil {
		t.Fatal(err)
	}
	rooms := &fakeRooms{md: md, save: save}
	return &Service{Rooms: rooms, Exporter: ex, SaveEvery: time.Hour, SaveWait: 10 * time.Millisecond}, rooms
}

func TestRoom(t *testing.T) {
	s, rooms := testService(t)
	r, err := s.Room(context.Background(), "room")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Players) != 2 {
		t.Fatalf("players = %+v", r.Players)
	}
	alice, bob := r.Players[0], r.Players[1]
	if alice.Name != "Alice" || alice.Status != "Disconnected" || alice.Total != 25 || alice.Checked == 0 || alice.Checked == 25 {
		t.Errorf("alice = %+v", alice)
	}
	if bob.Status != "Goal Completed" || bob.Checked != 25 || bob.Percent != "100.00" || bob.LastActivity.IsZero() {
		t.Errorf("bob = %+v", bob)
	}
	if r.Total.Completed != 1 || r.Total.Players != 2 || r.Total.Locations != 50 {
		t.Errorf("total = %+v", r.Total)
	}
	if n, err := s.Locations(context.Background(), "room"); err != nil || n[1] != 25 || n[2] != 25 {
		t.Errorf("locations = %v, %v", n, err)
	}
	if len(r.Hints) != 1 || r.Hints[0].Finder != "Alice" || r.Hints[0].Entrance != "Vanilla" || r.Hints[0].Found {
		t.Errorf("hints = %+v", r.Hints)
	}

	if _, err := s.Room(context.Background(), "room"); err != nil {
		t.Fatal(err)
	}
	if rooms.requests != 1 {
		t.Errorf("asked the room to save %d times within SaveEvery, want 1", rooms.requests)
	}
}

func TestPlayer(t *testing.T) {
	s, _ := testService(t)
	p, err := s.Player(context.Background(), "room", 1)
	if err != nil {
		t.Fatal(err)
	}
	received := 0
	for _, it := range p.Items {
		received += it.Count
		if it.Name == "" || it.Name[0] == 'U' {
			t.Errorf("item without a name: %+v", it)
		}
	}
	checked := 0
	for _, l := range p.Locations {
		if l.Checked {
			checked++
		}
	}
	if len(p.Locations) != 25 || checked != p.Checked || received == 0 {
		t.Errorf("%d locations, %d checked (want %d), %d items received", len(p.Locations), checked, p.Checked, received)
	}
	if len(p.Hints) != 1 {
		t.Errorf("hints = %+v", p.Hints)
	}
	if _, err := s.Player(context.Background(), "room", 9); err != ErrNoSuchPlayer {
		t.Errorf("slot 9: err = %v", err)
	}
}

func TestStartingItemClass(t *testing.T) {
	d := newData(apexport.Multidata{
		Slots: []apexport.Slot{{Slot: 1, Name: "Alice", Game: "G", Type: "player"}},
		Locations: map[string]map[string]apexport.Placement{
			"1": {"10": {Item: 5, Receiver: 1, Flags: 2}, "11": {Item: 5, Receiver: 1, Flags: 1}},
		},
		Precollected: map[string][]int64{"1": {5, 6}},
	})
	if got := ItemClass(d.placedFlags[1][5]); got != "item progression" {
		t.Errorf("item placed as useful and progression: class %q", got)
	}
	if got := ItemClass(d.placedFlags[1][6]); got != "item" {
		t.Errorf("item never placed: class %q", got)
	}
}

func TestCatalog(t *testing.T) {
	s, _ := testService(t)
	c, err := s.Catalog(context.Background(), "room", 1)
	if err != nil {
		t.Fatal(err)
	}
	copies := 0
	for _, it := range c.Items {
		copies += it.Copies
		if it.Name == "" || it.Name[0] == 'U' || it.Copies == 0 {
			t.Errorf("item %+v", it)
		}
	}
	if len(c.Locations) != 25 || copies == 0 {
		t.Errorf("%d locations, %d item copies", len(c.Locations), copies)
	}
	if _, err := s.Catalog(context.Background(), "room", 9); err != ErrNoSuchPlayer {
		t.Errorf("slot 9: err = %v", err)
	}
}
