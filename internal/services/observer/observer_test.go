package observer

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/bloomyindev/ilots-manager/internal/services/runner"
)

// startRoom runs the repo's MultiServer on the 2-player ChecksFinder seed (Alice, Bob).
func startRoom(t *testing.T) (*runner.Runner, Room) {
	t.Helper()
	python := "../../../third_party/.venv/bin/python"
	if _, err := os.Stat(python); err != nil {
		t.Skip("no Archipelago venv; run make archipelago")
	}
	r := &runner.Runner{Python: python, Archipelago: "../../../third_party/archipelago",
		IdleShutdown: time.Hour, ReadyTimeout: 30 * time.Second}

	dir := t.TempDir()
	data, err := os.ReadFile("../apexport/testdata/checksfinder-2p.zip")
	if err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed.zip")
	if err := os.WriteFile(seed, data, 0o600); err != nil {
		t.Fatal(err)
	}
	room := runner.Room{ID: "obs", Password: "pw", ServerPassword: "admin", Seed: seed,
		LogFile: filepath.Join(dir, "server.log")}
	port, err := r.Ensure(context.Background(), room)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop(room.ID, 10*time.Second) })
	return r, Room{ID: room.ID, Port: port, Password: "pw", SlotName: "Alice"}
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
	goals, releases := make(chan int, 10), make(chan int, 10)
	o := &Observer{Alive: r.Running, Retry: 200 * time.Millisecond,
		Goal:     func(_ string, slot int) { goals <- slot },
		Released: func(_ string, slot int) { releases <- slot }}
	defer o.Close()
	o.Watch(room)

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
	if len(goals) != 1 || <-goals != 2 {
		t.Error("want one goal reported, Bob's")
	}

	if !r.Command(room.ID, "/release Alice") {
		t.Fatal("the room took no command")
	}
	eventually(t, "Alice's release", func() bool {
		select {
		case slot := <-releases:
			return slot == 1
		default:
			return false
		}
	})

	// A new session has to report the goal again: it may have been reached while nobody watched.
	o.Forget(room.ID)
	o.Watch(room)
	eventually(t, "Bob's goal after a reconnect", func() bool { return len(goals) == 1 })
}

type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) record(_, typ string, payload []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, typ+" "+string(payload))
}

func (r *recorder) has(typ, text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.events, func(e string) bool {
		return strings.HasPrefix(e, typ+" ") && strings.Contains(e, text)
	})
}

func TestObserverRecordsEvents(t *testing.T) {
	r, room := startRoom(t)
	rec := &recorder{}
	o := &Observer{Alive: r.Running, Retry: 200 * time.Millisecond, Record: rec.record}
	defer o.Close()
	o.Watch(room)
	time.Sleep(time.Second)

	bob := player(t, room.Port, "Bob")
	defer func() { _ = bob.CloseNow() }()
	eventually(t, "Bob's join", func() bool { return rec.has("Join", "Bob") })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := wsjson.Write(ctx, bob, []any{map[string]any{"cmd": "Say", "text": "hello there"}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the chat line", func() bool { return rec.has("Chat", "hello there") })

	if rec.has("Join", "Alice") || rec.has("Tutorial", "") {
		t.Errorf("logged the observer's own connection: %v", rec.events)
	}
}

func TestObserverStopsWithItsRoom(t *testing.T) {
	r, room := startRoom(t)
	o := &Observer{Alive: r.Running, Retry: 200 * time.Millisecond}
	defer o.Close()
	o.Watch(room)
	time.Sleep(500 * time.Millisecond)

	r.Stop(room.ID, 10*time.Second)
	eventually(t, "the observer to forget the room", func() bool { return o.States(room.ID) == nil })
}

func TestObserverQuietWhenRoomExitsAfterItsSocket(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)

	srv := httptest.NewServer(http.NotFoundHandler())
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	srv.Close()

	checks := 0
	o := &Observer{Retry: time.Millisecond, Alive: func(string) bool { checks++; return checks == 1 }}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	w := &watch{clients: map[int]int{}, status: map[int]int{}, changed: func() {}}
	o.run(ctx, w, Room{ID: "r", Port: port})

	if ctx.Err() != nil {
		t.Fatal("the observer kept retrying a room that exited")
	}
	if logs.Len() != 0 {
		t.Errorf("logged a normal sleep: %s", logs.String())
	}
}

func TestObserverRefusedWithWrongPassword(t *testing.T) {
	r, room := startRoom(t)
	o := &Observer{Alive: r.Running, Retry: time.Hour}
	defer o.Close()
	w := &watch{password: "wrong", clients: map[int]int{}, status: map[int]int{}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := w.session(ctx, Room{ID: room.ID, Port: room.Port, SlotName: room.SlotName})
	if err == nil || !isRefused(err) {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func isRefused(err error) bool { return errors.Is(err, errRefused) }

func TestGapReportedOnceBack(t *testing.T) {
	var got []string
	w := &watch{record: func(typ string, payload []byte) { got = append(got, typ+" "+string(payload)) }}
	w.reportGap()
	if len(got) != 0 {
		t.Fatalf("a first connection reported a gap: %v", got)
	}
	w.lost = time.Now().Add(-90 * time.Second)
	w.reportGap()
	w.reportGap()
	if len(got) != 1 || !strings.HasPrefix(got[0], "ObserverGap ") || !strings.Contains(got[0], "for 1m30s") {
		t.Errorf("recorded = %v", got)
	}
}
