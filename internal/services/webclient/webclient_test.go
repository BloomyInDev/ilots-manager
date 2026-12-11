package webclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/bloomyindev/ilots-manager/internal/services/runner"
	"github.com/bloomyindev/ilots-manager/internal/services/tracker"
)

// startRoom runs the repo's MultiServer on the 2-player ChecksFinder seed (Alice, Bob).
func startRoom(t *testing.T) Target {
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
	room := runner.Room{ID: "web", Password: "pw", ServerPassword: "admin", Seed: seed,
		LogFile: filepath.Join(dir, "server.log")}
	port, err := r.Ensure(context.Background(), room)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop(room.ID, 10*time.Second) })
	return Target{RoomID: room.ID, Port: port, Password: "pw", Slot: 1, SlotName: "Alice"}
}

type fakeCommands struct{}

func (fakeCommands) Command(_ string, _ int, text string) func(context.Context) []string {
	if text != "!deaths" {
		return nil
	}
	return func(context.Context) []string { return []string{"Alice: 3"} }
}

// collector drains a session the way the stream handler does.
type collector struct {
	mu    sync.Mutex
	msgs  []Message
	state *State
}

func (c *collector) follow(sess *Session) {
	for {
		select {
		case <-sess.Done():
			return
		case <-sess.Changed():
			msgs, st := sess.Take()
			c.mu.Lock()
			c.msgs = append(c.msgs, msgs...)
			if st != nil {
				c.state = st
			}
			c.mu.Unlock()
		}
	}
}

func (c *collector) has(typ, text string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.msgs {
		if m.Type == typ && strings.Contains(string(m.Payload), text) {
			return true
		}
	}
	return false
}

func (c *collector) current() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == nil {
		return State{}
	}
	return *c.state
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

func TestSessionHints(t *testing.T) {
	target := startRoom(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	svc := &Service{Commands: fakeCommands{}}
	sess, err := svc.Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	c := &collector{}
	go c.follow(sess)

	eventually(t, "the first state", func() bool { return c.current().Locations == 25 })
	if st := c.current(); st.Cost() == 0 || st.CheckPoints == 0 {
		t.Fatalf("state = %+v", st)
	}
	if got, ok := svc.Get(sess.ID, target.RoomID, 1); !ok || got != sess {
		t.Error("Get does not find the session")
	}
	if _, ok := svc.Get(sess.ID, target.RoomID, 2); ok {
		t.Error("Get finds the session under another slot")
	}

	// Alice's game checks five locations, which earns the points for a hint.
	alice, missing := aliceGame(t, ctx, target.Port)
	defer func() { _ = alice.CloseNow() }()
	if err := wsjson.Write(ctx, alice, []any{map[string]any{"cmd": "LocationChecks", "locations": missing[:5]}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the points", func() bool { return c.current().Points == 5*c.current().CheckPoints })
	if len(c.current().Checked) != 5 {
		t.Errorf("checked = %v", c.current().Checked)
	}

	if err := sess.Say(ctx, "!hint Map Bombs"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the hint", func() bool { return len(c.current().Hints) > 0 })
	eventually(t, "the hint's line", func() bool { return c.has("Hint", "") })

	if err := sess.Say(ctx, "!deaths"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the module's answer", func() bool { return c.has("CommandResult", "Alice: 3") })

	if err := sess.Say(ctx, "two\nlines"); !errors.Is(err, ErrBadText) {
		t.Errorf("a line break: err = %v", err)
	}

	sess.Close()
	if _, ok := svc.Get(sess.ID, target.RoomID, 1); ok {
		t.Error("a closed session is still listed")
	}
}

// aliceGame connects as Alice's game client and returns her missing locations.
func aliceGame(t *testing.T, ctx context.Context, port int) (*websocket.Conn, []int64) {
	t.Helper()
	c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+strconv.Itoa(port), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadLimit(1 << 20)
	err = wsjson.Write(ctx, c, []any{map[string]any{
		"cmd": "Connect", "name": "Alice", "game": "ChecksFinder", "password": "pw", "tags": []string{},
		"items_handling": 7, "uuid": "test-alice", "slot_data": false,
		"version": map[string]any{"major": 0, "minor": 6, "build": 8, "class": "Version"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for {
		var packets []packet
		if err := wsjson.Read(ctx, c, &packets); err != nil {
			t.Fatal(err)
		}
		for _, p := range packets {
			if p.Cmd == "Connected" {
				return c, p.Missing
			}
		}
	}
}

func TestOpenRefused(t *testing.T) {
	target := startRoom(t)
	target.Password = "wrong"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := (&Service{}).Open(ctx, target)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "InvalidPassword") {
		t.Fatalf("err = %v", err)
	}
}

type fakeNames struct{}

func (fakeNames) Player(slot int) string      { return map[int]string{1: "Alice", 2: "Bob"}[slot] }
func (fakeNames) Item(_ int, id int64) string { return map[int64]string{10: "Sword", 11: "Rupee"}[id] }
func (fakeNames) Location(_ int, id int64) string {
	return map[int64]string{100: "Chest", 200: "Cave"}[id]
}

func TestView(t *testing.T) {
	c := tracker.Catalog{
		Items: []tracker.CatalogItem{
			{ID: 11, Name: "Rupee", Class: "item", Copies: 3},
			{ID: 10, Name: "Sword", Class: "item progression", Copies: 2},
			{ID: 12, Name: "Bow", Class: "item useful", Copies: 1},
		},
		Locations: []tracker.CatalogLocation{{ID: 100, Name: "Chest"}, {ID: 101, Name: "Shelf"}},
	}
	st := State{Points: 7, HintCost: 10, CheckPoints: 2, Locations: 40,
		Checked: map[int64]bool{101: true}, Found: map[int64]int{10: 1, 12: 1},
		Hints: []Hint{
			{Receiving: 1, Finding: 2, Item: 10, Location: 200},
			{Receiving: 2, Finding: 1, Item: 11, Location: 100},
			{Receiving: 1, Finding: 2, Item: 11, Location: 200, Found: true},
		}}
	v := View(c, st, fakeNames{}, 1)
	// A hint costs 4 of the 40 locations: 7 points pay for one, the second needs 1 more point, so 1 check.
	if v.Cost != 4 || v.Afford != 1 || v.ChecksToNext != 1 || v.Unchecked != 39 {
		t.Errorf("view = %+v", v)
	}
	if len(v.Items) != 2 || v.Items[0].Name != "Sword" || v.Items[0].Left != 1 ||
		v.Items[0].Hinted != "Cave in Bob's world" || v.Items[1].Name != "Rupee" || v.Items[1].Hinted != "" {
		t.Errorf("items = %+v", v.Items)
	}
	if len(v.Locations) != 1 || v.Locations[0].Hinted != "Rupee for Bob" {
		t.Errorf("locations = %+v", v.Locations)
	}
	if (State{Locations: 40}).Cost() != 0 {
		t.Error("hint_cost 0 should make hints free")
	}
}
