package proxy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
	"github.com/bloomyindev/ilots-manager/internal/services/runner"
)

// groups keeps a death from Bob (slot 2) to Bob, and lets one whose cause says "pass" through.
type groups struct {
	mu    sync.Mutex
	slots []int
}

func (g *groups) TransformBounce(_ context.Context, _ string, slot int, packet json.RawMessage) (json.RawMessage, bool) {
	g.mu.Lock()
	g.slots = append(g.slots, slot)
	g.mu.Unlock()
	if strings.Contains(string(packet), "pass") {
		return packet, true
	}
	if strings.Contains(string(packet), "drop") {
		return nil, false
	}
	var fields map[string]any
	_ = json.Unmarshal(packet, &fields)
	fields["slots"], fields["operator"] = []int{slot}, "and"
	out, _ := json.Marshal(fields)
	return out, true
}

type records struct {
	mu   sync.Mutex
	list []string
}

func (r *records) record(_, typ string, payload []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, typ+" "+string(payload))
}

func (r *records) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.list...)
}

func TestRelayBounces(t *testing.T) {
	python := "../../../third_party/.venv/bin/python"
	if _, err := os.Stat(python); err != nil {
		t.Skip("no Archipelago venv; run make archipelago")
	}
	dir := t.TempDir()
	data, err := os.ReadFile("../apexport/testdata/checksfinder-2p.zip")
	if err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed.zip")
	if err := os.WriteFile(seed, data, 0o600); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	room := models.Room{ID: "abcd2345", Name: "Test", ServerPassword: "admin", CreatedAt: time.Now()}
	if err := database.CreateRoom(room, nil); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	eps := &entrypoints.Service{DB: database, List: []config.Entrypoint{{Type: config.Domain, Name: "domain",
		Host: "{room}.ap.test", Listen: "127.0.0.1:" + strconv.Itoa(port), PublicPort: 443}}}
	run := &runner.Runner{Python: python, Archipelago: "../../../third_party/archipelago", IdleShutdown: time.Hour,
		ReadyTimeout: 30 * time.Second}
	t.Cleanup(func() { run.StopAll(10 * time.Second) })
	g, rec := &groups{}, &records{}
	rooms := &fakeRooms{room: room, run: run, eps: eps, seed: seed}
	p := &Proxy{Rooms: rooms, Entrypoints: eps, WakeTimeout: 30 * time.Second, Bounces: g, Record: rec.record}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close(context.Background()) })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// The domain turns players away from a sleeping room.
	if _, err := rooms.Wake(ctx, room); err != nil {
		t.Fatal(err)
	}
	// player connects through the proxy with DeathLink on and waits until the server lets them in.
	player := func(name string) *gameClient {
		c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+strconv.Itoa(port), &websocket.DialOptions{Host: room.ID + ".ap.test"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		c.SetReadLimit(1 << 20)
		err = wsjson.Write(ctx, c, []any{map[string]any{
			"cmd": "Connect", "name": name, "game": "ChecksFinder", "password": "pw", "tags": []string{"DeathLink"},
			"items_handling": 7, "uuid": "test-" + name, "slot_data": false,
			"version": map[string]any{"major": 0, "minor": 6, "build": 8, "class": "Version"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		gc := &gameClient{c: c}
		if !gc.until(ctx, time.Minute, func(p packet) bool { return p.Cmd == "Connected" }) {
			t.Fatalf("%s never got in", name)
		}
		return gc
	}
	alice, bob := player("Alice"), player("Bob")

	death := func(cause string) {
		err := wsjson.Write(ctx, bob.c, []any{
			map[string]any{"cmd": "Say", "text": "about to " + cause},
			map[string]any{"cmd": "Bounce", "tags": []string{"DeathLink"},
				"data": map[string]any{"time": 1700000000.5, "source": "Bob", "cause": cause}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	bounced := func(cause string) func(packet) bool {
		return func(p packet) bool { return p.Cmd == "Bounced" && p.Data.Cause == cause }
	}

	death("grouped")
	if !bob.until(ctx, 5*time.Second, bounced("grouped")) {
		t.Error("Bob did not get his own grouped death back")
	}
	death("drop")
	death("pass")
	// The server handles a client's packets in order: once Alice has the third death, the first
	// two would have reached her already.
	if !alice.until(ctx, 5*time.Second, bounced("pass")) {
		t.Fatal("a death the module passed never reached Alice")
	}
	if alice.saw(bounced("grouped")) || alice.saw(bounced("drop")) {
		t.Error("Alice got a death outside her group")
	}
	// MultiServer sends chat from a task of its own, so a later death can overtake it.
	said := func(p packet) bool { return p.Cmd == "PrintJSON" && strings.Contains(p.text(), "about to drop") }
	if !alice.saw(said) && !alice.until(ctx, 5*time.Second, said) {
		t.Error("dropping the bounce dropped the Say sent with it")
	}

	g.mu.Lock()
	if len(g.slots) != 3 || g.slots[0] != 2 {
		t.Errorf("transform saw slots %v", g.slots)
	}
	g.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for len(rec.all()) < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	got := rec.all()
	if len(got) != 3 {
		t.Fatalf("recorded %v", got)
	}
	for _, r := range got {
		if !strings.HasPrefix(r, `DeathLink {"cmd":"Bounced"`) || strings.Contains(r, "slots") {
			t.Errorf("recorded %s", r)
		}
	}
}

type packet struct {
	Cmd  string `json:"cmd"`
	Data struct {
		Cause string `json:"cause"`
	} `json:"data"`
	Raw json.RawMessage `json:"-"`
}

func (p packet) text() string { return string(p.Raw) }

// gameClient keeps every packet it read, for checks on what it got and didn't.
type gameClient struct {
	c    *websocket.Conn
	seen []packet
}

func (g *gameClient) saw(match func(packet) bool) bool {
	for _, p := range g.seen {
		if match(p) {
			return true
		}
	}
	return false
}

// until reads until a packet matches, false on timeout.
func (g *gameClient) until(ctx context.Context, d time.Duration, match func(packet) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	for {
		var raws []json.RawMessage
		if err := wsjson.Read(ctx, g.c, &raws); err != nil {
			return false
		}
		for _, raw := range raws {
			var p packet
			_ = json.Unmarshal(raw, &p)
			p.Raw = raw
			g.seen = append(g.seen, p)
			if match(p) {
				return true
			}
		}
	}
}
