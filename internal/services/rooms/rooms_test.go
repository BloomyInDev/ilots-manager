package rooms

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/apexport"
	"github.com/bloomyindev/ilots-manager/internal/services/observer"
	"github.com/bloomyindev/ilots-manager/internal/services/runner"
)

func testService(t *testing.T) *Service {
	t.Helper()
	python := "../../../third_party/.venv/bin/python"
	if _, err := os.Stat(python); err != nil {
		t.Skip("no Archipelago venv; run make archipelago")
	}
	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.CreateUser(models.User{Username: "owner", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	archipelago := "../../../third_party/archipelago"
	run := &runner.Runner{Python: python, Archipelago: archipelago, BindHost: "127.0.0.1",
		IdleShutdown: time.Hour, ReadyTimeout: 30 * time.Second}
	obs := &observer.Observer{Alive: run.Running, Retry: time.Second}
	t.Cleanup(obs.Close)
	return &Service{
		DB:       database,
		Exporter: apexport.Exporter{Python: python, Archipelago: archipelago},
		Runner:   run,
		Observer: obs,
		Dir:      filepath.Join(dir, "rooms"), PortMin: 41000, PortMax: 41001,
	}
}

// ownerID is the account testService creates first.
const ownerID = 1

func seed(t *testing.T) io.Reader {
	t.Helper()
	data, err := os.ReadFile("../apexport/testdata/checksfinder-2p.zip")
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(data)
}

func TestCreateFilesAndDelete(t *testing.T) {
	s := testService(t)
	room, err := s.Create(context.Background(), ownerID, "Friday run", "pw", ".zip", seed(t))
	if err != nil {
		t.Fatal(err)
	}
	if room.Port != 41000 || room.APVersion != "0.6.8" || len(room.ID) != 8 {
		t.Errorf("room = %+v", room)
	}
	if _, slots, err := s.Room(room.ID); err != nil || len(slots) != 2 {
		t.Errorf("slots = %+v, err %v", slots, err)
	}

	files, err := s.Files(room.ID)
	if err != nil || len(files) != 0 {
		t.Errorf("ChecksFinder has no patch files, got %+v, err %v", files, err)
	}
	spoiler := s.SpoilerName(room.ID)
	if spoiler == "" {
		t.Fatal("no spoiler found in the zip")
	}
	if _, err := s.OpenFile(room.ID, spoiler, false); !errors.Is(err, ErrNoSuchFile) {
		t.Errorf("spoiler readable without the owner flag: err = %v", err)
	}
	rc, err := s.OpenFile(room.ID, spoiler, true)
	if err != nil {
		t.Fatal(err)
	}
	rc.Close()

	second, err := s.Create(context.Background(), ownerID, "Second", "", ".zip", seed(t))
	if err != nil || second.Port != 41001 {
		t.Fatalf("second room: port %d, err %v", second.Port, err)
	}
	if _, err := s.Create(context.Background(), ownerID, "Third", "", ".zip", seed(t)); !errors.Is(err, ErrNoFreePort) {
		t.Errorf("full range: err = %v, want ErrNoFreePort", err)
	}

	if err := s.Delete(room.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.roomDir(room.ID)); !os.IsNotExist(err) {
		t.Errorf("room folder left behind: %v", err)
	}
}

func TestCreateRejectsGarbage(t *testing.T) {
	s := testService(t)
	_, err := s.Create(context.Background(), ownerID, "Bad", "", ".zip", bytes.NewReader([]byte("not a zip")))
	if !errors.Is(err, ErrNotAMultiworld) {
		t.Fatalf("err = %v, want ErrNotAMultiworld", err)
	}
	if entries, _ := os.ReadDir(s.Dir); len(entries) != 0 {
		t.Errorf("a failed upload left %d folders behind", len(entries))
	}
}
