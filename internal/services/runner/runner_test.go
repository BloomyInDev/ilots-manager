package runner

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// testRunner runs the repo's own MultiServer.py; `make archipelago` sets it up.
func testRunner(t *testing.T) *Runner {
	t.Helper()
	python := "../../../third_party/.venv/bin/python"
	if _, err := os.Stat(python); err != nil {
		t.Skip("no Archipelago venv; run make archipelago")
	}
	return &Runner{Python: python, Archipelago: "../../../third_party/archipelago",
		IdleShutdown: time.Hour, ReadyTimeout: 30 * time.Second}
}

func copySeed(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile("../apexport/testdata/checksfinder-2p.zip")
	if err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed.zip")
	if err := os.WriteFile(seed, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return seed
}

func TestEnsureStartsAndStopSaves(t *testing.T) {
	r := testRunner(t)
	dir := t.TempDir()
	room := Room{ID: "test", Password: "pw", ServerPassword: "admin",
		Seed: copySeed(t, dir), LogFile: filepath.Join(dir, "server.log")}
	exited := make(chan string, 1)
	r.OnExit = func(id string, ready bool) {
		if !ready {
			t.Error("OnExit says the room never got ready")
		}
		exited <- id
	}
	readies := 0
	r.OnReady = func(string) { readies++ }

	port, err := r.Ensure(context.Background(), room)
	if err != nil {
		log, _ := os.ReadFile(room.LogFile)
		t.Fatalf("ensure: %v\n%s", err, log)
	}
	if !r.Running("test") {
		t.Fatal("room not reported running")
	}
	if again, err := r.Ensure(context.Background(), room); err != nil || again != port {
		t.Fatalf("second ensure on a running room: %v", err)
	}
	if readies != 1 {
		t.Errorf("OnReady ran %d times for one start", readies)
	}

	r.Stop("test", 10*time.Second)
	select {
	case id := <-exited:
		if id != "test" {
			t.Errorf("OnExit got %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Error("OnExit not called")
	}
	if r.Running("test") {
		t.Error("room still reported running after Stop")
	}
	if _, err := os.Stat(room.SaveFile()); err != nil {
		t.Errorf("no save file after a clean stop: %v", err)
	}
	if conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
		conn.Close()
		t.Error("port still open after Stop")
	}
}

func TestEnsureReportsAnEarlyExit(t *testing.T) {
	r := testRunner(t)
	dir := t.TempDir()
	room := Room{ID: "bad", ServerPassword: "admin",
		Seed: filepath.Join(dir, "missing.zip"), LogFile: filepath.Join(dir, "server.log")}
	if _, err := r.Ensure(context.Background(), room); err == nil {
		t.Fatal("want an error for a missing seed")
	}
}

func TestCommandSaves(t *testing.T) {
	r := testRunner(t)
	dir := t.TempDir()
	room := Room{ID: "cmd", ServerPassword: "admin",
		Seed: copySeed(t, dir), LogFile: filepath.Join(dir, "server.log")}
	if _, err := r.Ensure(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	defer r.Stop(room.ID, 10*time.Second)

	if !r.Command(room.ID, "/save") {
		t.Fatal("Command on a running room returned false")
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(room.SaveFile()); err == nil {
			return
		}
	}
	log, _ := os.ReadFile(room.LogFile)
	t.Fatalf("no save file after /save\n%s", log)
}

func TestCommandOnAsleepRoom(t *testing.T) {
	if (&Runner{}).Command("nope", "/save") {
		t.Fatal("Command on an asleep room returned true")
	}
}
