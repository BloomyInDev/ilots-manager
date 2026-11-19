package observer

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/bloomyindev/ilots-manager/internal/services/runner"
)

// startRoom runs the repo's MultiServer on the 2-player ChecksFinder seed (Alice, Bob).
func startRoom(t *testing.T) (*runner.Runner, runner.Room) {
	t.Helper()
	python := "../../../third_party/.venv/bin/python"
	if _, err := os.Stat(python); err != nil {
		t.Skip("no Archipelago venv; run make archipelago")
	}
	r := &runner.Runner{Python: python, Archipelago: "../../../third_party/archipelago", BindHost: "127.0.0.1",
		IdleShutdown: time.Hour, ReadyTimeout: 30 * time.Second}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	dir := t.TempDir()
	data, err := os.ReadFile("../apexport/testdata/checksfinder-2p.zip")
	if err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed.zip")
	if err := os.WriteFile(seed, data, 0o600); err != nil {
		t.Fatal(err)
	}
	room := runner.Room{ID: "obs", Port: port, Password: "pw", ServerPassword: "admin", Seed: seed,
		LogFile: filepath.Join(dir, "server.log")}
	if err := r.Ensure(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop(room.ID, 10*time.Second) })
	return r, room
}

// player connects like a real game client and returns the connection.
func player(t *testing.T, port int, name string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+itoa(port), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(1 << 20)
	err = wsjson.Write(ctx, c, []any{map[string]any{
		"cmd": "Connect", "name": name, "game": "ChecksFinder", "password": "pw", "tags": []string{},
		"items_handling": 7, "uuid": "test-" + name, "slot_data": false,
		"version": map[string]any{"major": 0, "minor": 6, "build": 8, "class": "Version"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestObserverFollowsPlayers(t *testing.T) {
	r, room := startRoom(t)
	o := &Observer{Alive: r.Running, Retry: 200 * time.Millisecond}
	defer o.Close()
	o.Watch(Room{ID: room.ID, Port: room.Port, Password: "pw", SlotName: "Alice"})

	// The observer sits on Alice's slot; that must not count as Alice being online.
	time.Sleep(time.Second)
	if o.States(room.ID)[1].Online {
		t.Fatal("the observer itself shows up as Alice online")
	}

	bob := player(t, room.Port, "Bob")
	eventually(t, "Bob online", func() bool { return o.States(room.ID)[2].Online })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, bob, []any{map[string]any{"cmd": "StatusUpdate", "status": 30}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Bob at goal", func() bool { return o.States(room.ID)[2].Goal })

	bob.Close(websocket.StatusNormalClosure, "")
	eventually(t, "Bob offline", func() bool { return !o.States(room.ID)[2].Online })
	if !o.States(room.ID)[2].Goal {
		t.Error("Bob lost his goal on disconnect")
	}
}

func TestObserverStopsWithItsRoom(t *testing.T) {
	r, room := startRoom(t)
	o := &Observer{Alive: r.Running, Retry: 200 * time.Millisecond}
	defer o.Close()
	o.Watch(Room{ID: room.ID, Port: room.Port, Password: "pw", SlotName: "Alice"})
	time.Sleep(500 * time.Millisecond)

	r.Stop(room.ID, 10*time.Second)
	eventually(t, "the observer to forget the room", func() bool { return o.States(room.ID) == nil })
}

func TestObserverRefusedWithWrongPassword(t *testing.T) {
	r, room := startRoom(t)
	o := &Observer{Alive: r.Running, Retry: time.Hour}
	defer o.Close()
	w := &watch{clients: map[int]int{}, status: map[int]int{}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := w.session(ctx, Room{ID: room.ID, Port: room.Port, Password: "wrong", SlotName: "Alice"})
	if err == nil || !isRefused(err) {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func isRefused(err error) bool { return errors.Is(err, errRefused) }
