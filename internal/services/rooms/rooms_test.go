package rooms

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/apexport"
	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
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
	eps := &entrypoints.Service{DB: database, List: []config.Entrypoint{
		{Type: config.Domain, Name: "domain", Label: "Domain", Default: true, Host: "{room}.ap.test", PublicPort: 38281, TLS: true},
		{Type: config.PortPool, Name: "vps", Label: "VPS", Default: true, PublicHost: "vps.test", Ports: []int{41000}, Lease: config.LeaseWake},
	}}
	run := &runner.Runner{Python: python, Archipelago: archipelago, IdleShutdown: time.Hour,
		ReadyTimeout: 30 * time.Second, OnExit: func(id string, _ bool) { _ = eps.Release(id) }}
	t.Cleanup(func() { run.StopAll(10 * time.Second) })
	obs := &observer.Observer{Alive: run.Running, Retry: time.Second}
	t.Cleanup(obs.Close)
	return &Service{
		DB:          database,
		Exporter:    apexport.Exporter{Python: python, Archipelago: archipelago},
		Runner:      run,
		Observer:    obs,
		Entrypoints: eps,
		Dir:         filepath.Join(dir, "rooms"),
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
	room, err := s.Create(context.Background(), ownerID, "Friday run", "pw", ".zip", seed(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if room.APVersion != "0.6.8" || len(room.ID) != 8 {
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

	if err := s.Delete(room.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.roomDir(room.ID)); !os.IsNotExist(err) {
		t.Errorf("room folder left behind: %v", err)
	}
}

func TestWakeLeasesAnAddress(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	first, err := s.Create(ctx, ownerID, "First", "pw", ".zip", seed(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Create(ctx, ownerID, "Second", "pw", ".zip", seed(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	addresses := func(id string) string {
		t.Helper()
		addrs, err := s.Addresses(id)
		if err != nil {
			t.Fatal(err)
		}
		var vals []string
		for _, a := range addrs {
			vals = append(vals, a.Value)
		}
		return strings.Join(vals, " ")
	}

	if _, err := s.Wake(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Wake(ctx, second); err != nil {
		t.Fatal(err)
	}
	if got, want := addresses(first.ID), "wss://"+first.ID+".ap.test:38281 vps.test:41000"; got != want {
		t.Errorf("first: %q, want %q", got, want)
	}
	if got, want := addresses(second.ID), "wss://"+second.ID+".ap.test:38281"; got != want {
		t.Errorf("second, pool full: %q, want %q", got, want)
	}

	// The room going to sleep hands its port back to the pool.
	s.Runner.Stop(first.ID, 10*time.Second)
	if _, err := s.Wake(ctx, second); err != nil {
		t.Fatal(err)
	}
	if got := addresses(second.ID); !strings.HasSuffix(got, "vps.test:41000") {
		t.Errorf("second after first slept: %q", got)
	}
}

func TestWakeAsync(t *testing.T) {
	s := testService(t)
	changes := make(chan string, 16)
	s.Changed = func(id string) { changes <- id }
	room, err := s.Create(context.Background(), ownerID, "Room", "pw", ".zip", seed(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.State(room.ID); got != Asleep {
		t.Fatalf("before: %s", got)
	}

	s.WakeAsync(room)
	s.WakeAsync(room)
	if got := s.State(room.ID); got != Starting {
		t.Errorf("right after: %s", got)
	}
	deadline := time.After(30 * time.Second)
	for s.State(room.ID) != Running {
		select {
		case <-changes:
		case <-deadline:
			t.Fatalf("never running, last state %s", s.State(room.ID))
		}
	}
	if s.WakeFailed(room.ID) {
		t.Error("failed after a good start")
	}
}

func TestStopThenWake(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	room, err := s.Create(ctx, ownerID, "Room", "pw", ".zip", seed(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Stop(room.ID)
	if _, err := s.Wake(ctx, room); err != nil {
		t.Fatal(err)
	}
	s.Stop(room.ID)
	if got := s.State(room.ID); got != Asleep {
		t.Fatalf("after Stop: %s", got)
	}
	if _, err := s.Wake(ctx, room); err != nil {
		t.Fatalf("wake after Stop: %v", err)
	}
}

func TestWakeAsyncFailure(t *testing.T) {
	s := testService(t)
	changes := make(chan string, 16)
	s.Changed = func(id string) { changes <- id }
	room, err := s.Create(context.Background(), ownerID, "Room", "pw", ".zip", seed(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.roomDir(room.ID), "seed.zip")); err != nil {
		t.Fatal(err)
	}

	s.WakeAsync(room)
	<-changes
	<-changes
	if got := s.State(room.ID); got != Asleep || !s.WakeFailed(room.ID) {
		t.Errorf("state %s, failed %v; want asleep and failed", got, s.WakeFailed(room.ID))
	}
}

func TestCreateRejectsGarbage(t *testing.T) {
	s := testService(t)
	_, err := s.Create(context.Background(), ownerID, "Bad", "", ".zip", bytes.NewReader([]byte("not a zip")), nil)
	if !errors.Is(err, ErrNotAMultiworld) {
		t.Fatalf("err = %v, want ErrNotAMultiworld", err)
	}
	if entries, _ := os.ReadDir(s.Dir); len(entries) != 0 {
		t.Errorf("a failed upload left %d folders behind", len(entries))
	}
}
