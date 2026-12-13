package modules

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

// testUpstream stands for what ap-export reads from MultiServer: "hint_location" has our wording,
// "newcmd" only its docstring.
var testUpstream = []Command{
	{Name: "help", Help: "Returns the help listing"},
	{Name: "players", Help: "Get information about connected and missing players."},
	{Name: "hint_location", Args: "[location]", Help: "Use !hint_location {location_name},\nfor example ..."},
	{Name: "newcmd", Args: "<thing>", Help: "Does something new.\nMore lines."},
}

func TestParseCommand(t *testing.T) {
	for _, tc := range []struct {
		text, name, args string
		ok               bool
	}{
		{"!deaths", "deaths", "", true},
		{"  !Deaths  Bob  the builder ", "deaths", "Bob  the builder", true},
		{"!deaths\tBob", "deaths", "Bob", true},
		{"hello !deaths", "", "", false},
		{"!", "", "", false},
		{"", "", "", false},
	} {
		name, args, ok := parseCommand(tc.text)
		if name != tc.name || args != tc.args || ok != tc.ok {
			t.Errorf("parseCommand(%q) = %q, %q, %v", tc.text, name, args, ok)
		}
	}
}

// commandHost loads one copy of the probe per settings entry, under that ID, none enabled yet.
func commandHost(t *testing.T, settings map[string]map[string]string) (*Host, models.Room, *[]said) {
	t.Helper()
	probe, err := os.ReadFile(filepath.Join(probeDir, "probe.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for id := range settings {
		if err := os.WriteFile(filepath.Join(dir, id+".wasm"), probe, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	room := models.Room{ID: "abc", Name: "Room", ServerPassword: "x", SeedName: "1", APVersion: "0.6.8",
		CreatedAt: time.Now()}
	if err := database.CreateRoom(room, []models.Slot{{Slot: 1, Name: "Alice", Game: "A", Type: "player"},
		{Slot: 2, Name: "Bob", Game: "B", Type: "player"}}); err != nil {
		t.Fatal(err)
	}
	var lines []said
	h := &Host{DB: database, Timeout: 5 * time.Second, Settings: settings, Upstream: testUpstream, Say: func(roomID, text string) bool {
		lines = append(lines, said{roomID, text})
		return true
	}}
	if err := h.Load(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(context.Background()) })
	return h, room, &lines
}

func TestCommandDispatch(t *testing.T) {
	ctx := context.Background()
	h, room, lines := commandHost(t, map[string]map[string]string{"probe": {"commands": "Ping,echo"}})
	if h.Command(room.ID, 2, "!ping") != nil {
		t.Fatal("a module the room did not enable answered")
	}
	if err := h.Enable(ctx, room, "probe"); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"ping", "hello !ping", "!pong", "!hint Lamp"} {
		if h.Command(room.ID, 2, text) != nil {
			t.Errorf("%q was taken as a module command", text)
		}
	}

	answer := h.Command(room.ID, 2, " !PING  a b")
	if answer == nil {
		t.Fatal("!PING was not taken as the probe's !ping")
	}
	if got := answer(ctx); !slices.Equal(got, []string{"pong a b"}) {
		t.Errorf("replies %q", got)
	}
	if !slices.Equal(*lines, []said{{"abc", "someone said a b"}}) {
		t.Errorf("said %v", *lines)
	}
	var in struct {
		Room    Room   `json:"room"`
		Slot    int    `json:"slot"`
		Command string `json:"command"`
		Args    string `json:"args"`
		Now     int64  `json:"now"`
	}
	if err := json.Unmarshal([]byte(probeKV(t, h, room, "command")), &in); err != nil {
		t.Fatal(err)
	}
	if in.Slot != 2 || in.Command != "ping" || in.Args != "a b" || in.Room.Base != "/rooms/abc/m/probe" || len(in.Room.Slots) != 2 {
		t.Errorf("on_command got %+v", in)
	}
	if d := time.Since(time.UnixMilli(in.Now)); d < 0 || d > time.Minute {
		t.Errorf("on_command got now %d, %s off", in.Now, d)
	}
}

func TestHelpListsModulesThenUpstream(t *testing.T) {
	ctx := context.Background()
	h, room, _ := commandHost(t, map[string]map[string]string{"probe": {"commands": "ping"}})
	if err := h.Enable(ctx, room, "probe"); err != nil {
		t.Fatal(err)
	}
	answer := h.Command(room.ID, 1, "!Help")
	if answer == nil {
		t.Fatal("!help went on to MultiServer")
	}
	got := answer(ctx)
	want := []string{
		"Commands of this room's modules:",
		"!ping [text]: Answers ping (Probe)",
		"Archipelago commands:",
		"!help: Lists the commands",
		"!players: Connected and missing players",
		"!hint_location [location]: Hints a location",
		"!newcmd <thing>: Does something new.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("!help said %q", got)
	}
}

func TestCommandClaimedTwice(t *testing.T) {
	ctx := context.Background()
	h, room, _ := commandHost(t, map[string]map[string]string{"a": {"commands": "ping"}, "b": {"commands": "PING"}})
	if err := h.Enable(ctx, room, "a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Enable(ctx, room, "b"); !errors.Is(err, ErrCommandTaken) {
		t.Fatalf("enabling a second !ping: %v", err)
	}
	if err := h.Enable(ctx, room, "a"); err != nil {
		t.Errorf("enabling a module again clashed with itself: %v", err)
	}
	if err := h.Disable(room.ID, "a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Enable(ctx, room, "b"); err != nil {
		t.Errorf("!ping stayed taken after its module was turned off: %v", err)
	}
}

func TestUpstreamCommandRefused(t *testing.T) {
	probe, err := os.ReadFile(filepath.Join(probeDir, "probe.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cmds := range []string{"Players", "!newcmd", "two words", "!"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "probe.wasm"), probe, 0o600); err != nil {
			t.Fatal(err)
		}
		h := &Host{Timeout: 5 * time.Second, Upstream: testUpstream,
			Settings: map[string]map[string]string{"probe": {"commands": cmds}}}
		if err := h.Load(context.Background(), dir); err == nil {
			h.Close(context.Background())
			t.Errorf("a module declaring %q loaded", cmds)
		}
	}
}
