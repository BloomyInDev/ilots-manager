package db

import (
	"testing"
)

func TestLeases(t *testing.T) {
	database := openTest(t)
	for _, id := range []string{"a", "b", "c"} {
		if err := database.CreateRoom(testRoom(id), nil); err != nil {
			t.Fatal(err)
		}
	}
	slots := []string{"40000", "40001"}
	acquire := func(room string) (string, bool) {
		t.Helper()
		slot, ok, err := database.AcquireLease("vps", slots, room)
		if err != nil {
			t.Fatal(err)
		}
		return slot, ok
	}

	if s, _ := acquire("a"); s != "40000" {
		t.Errorf("a got %s", s)
	}
	if s, _ := acquire("b"); s != "40001" {
		t.Errorf("b got %s", s)
	}
	if _, ok := acquire("c"); ok {
		t.Error("c got a slot from a full pool")
	}
	if s, _ := acquire("a"); s != "40000" {
		t.Errorf("a asking again got %s", s)
	}

	// a sleeps: c takes its slot; a, waking later, finds the pool full.
	if err := database.ReleaseLeases("a", []string{"vps"}); err != nil {
		t.Fatal(err)
	}
	if l, err := database.Lease("vps", "40000"); err != nil || l.RoomID != "a" || l.Active {
		t.Errorf("released lease = %+v, %v", l, err)
	}
	if s, ok := acquire("c"); !ok || s != "40000" {
		t.Errorf("c got %s, %v", s, ok)
	}
	if _, ok := acquire("a"); ok {
		t.Error("a took a slot back from c")
	}

	// b sleeps and wakes with nobody waiting: it gets its own slot back.
	if err := database.ReleaseLeases("b", []string{"vps"}); err != nil {
		t.Fatal(err)
	}
	if s, ok := acquire("b"); !ok || s != "40001" {
		t.Errorf("b back: %s, %v", s, ok)
	}
	if ls, _ := database.ActiveLeases("b"); len(ls) != 1 || ls[0].Slot != "40001" {
		t.Errorf("b's leases = %+v", ls)
	}
	if ls, err := database.Leases("vps"); err != nil || len(ls) != 2 || ls[0].LastUsed == 0 {
		t.Errorf("vps leases = %+v, %v", ls, err)
	}

	// The pool shrinks to one slot: the lease on the removed slot goes.
	if err := database.PruneLeases("vps", []string{"40000"}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Lease("vps", "40001"); err == nil {
		t.Error("a lease outlived its slot")
	}
	if err := database.PruneEntrypoints(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Lease("vps", "40000"); err == nil {
		t.Error("a lease outlived its entry point")
	}
}
