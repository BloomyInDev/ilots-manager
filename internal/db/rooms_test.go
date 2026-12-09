package db

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	database, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func testRoom(id string) models.Room {
	return models.Room{ID: id, Name: "Room " + id, ServerPassword: "admin",
		SeedName: "123", APVersion: "0.6.8", CreatedAt: time.Unix(1_700_000_000, 0)}
}

func TestCreateRoomRoundTrip(t *testing.T) {
	database := openTest(t)
	slots := []models.Slot{{Slot: 1, Name: "Alice", Game: "ChecksFinder", Type: "player"}}
	if err := database.CreateRoom(testRoom("abc"), slots); err != nil {
		t.Fatal(err)
	}

	got, err := database.Room("abc")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Room abc" || !got.CreatedAt.Equal(time.Unix(1_700_000_000, 0)) {
		t.Errorf("room = %+v", got)
	}
	gotSlots, err := database.Slots("abc")
	if err != nil || len(gotSlots) != 1 || gotSlots[0].Name != "Alice" {
		t.Errorf("slots = %+v, err %v", gotSlots, err)
	}
}

func TestCreateRoomConflicts(t *testing.T) {
	database := openTest(t)
	if err := database.CreateRoom(testRoom("abc"), nil); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateRoom(testRoom("abc"), nil); !errors.Is(err, ErrIDTaken) {
		t.Errorf("same id: err = %v, want ErrIDTaken", err)
	}
}

func TestDeleteRoomCascadesSlots(t *testing.T) {
	database := openTest(t)
	slots := []models.Slot{{Slot: 1, Name: "Alice", Game: "ChecksFinder", Type: "player"}}
	if err := database.CreateRoom(testRoom("abc"), slots); err != nil {
		t.Fatal(err)
	}
	if err := database.DeleteRoom("abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Room("abc"); !errors.Is(err, ErrNotFound) {
		t.Errorf("room after delete: err = %v", err)
	}
	if left, _ := database.Slots("abc"); len(left) != 0 {
		t.Errorf("slots left after delete: %+v", left)
	}
}

func TestPlayerCounts(t *testing.T) {
	database := openTest(t)
	slots := []models.Slot{{Slot: 1, Name: "A", Type: "player"}, {Slot: 2, Name: "B", Type: "player"},
		{Slot: 3, Name: "G", Type: "group"}}
	if err := database.CreateRoom(testRoom("abc"), slots); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateRoom(testRoom("def"), nil); err != nil {
		t.Fatal(err)
	}
	if n, err := database.PlayerCounts(); err != nil || n["abc"] != 2 || n["def"] != 0 {
		t.Errorf("players = %v, %v", n, err)
	}
}
