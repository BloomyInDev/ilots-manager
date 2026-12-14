package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

// modulesDir holds the deathlink module, probeDir the probe from testdata, dlgroupsDir dlgroups,
// trapsDir traps, checksDir checks, commandsDir commands, helpersDir helpers, noEventsDir the probe
// without its on_events export.
var modulesDir, probeDir, noEventsDir, dlgroupsDir, trapsDir, checksDir, commandsDir, helpersDir string

func TestMain(m *testing.M) {
	// The modules as they ship; make rebuilds only those whose sources changed.
	if out, err := exec.Command("make", "-C", "../../..", "modules").CombinedOutput(); err != nil {
		panic("make modules: " + string(out))
	}
	tmp, err := os.MkdirTemp("", "ilots-modules")
	if err != nil {
		panic(err)
	}
	modulesDir = moduleDir(tmp, "deathlink")
	dlgroupsDir = moduleDir(tmp, "dlgroups")
	trapsDir = moduleDir(tmp, "traps")
	checksDir = moduleDir(tmp, "checks")
	commandsDir = moduleDir(tmp, "commands")
	helpersDir = moduleDir(tmp, "helpers")
	probeDir = buildProbe(tmp, "probe")
	noEventsDir = buildProbe(tmp, "noevents", "-tags=noevents")
	code := m.Run()
	_ = os.RemoveAll(tmp)
	os.Exit(code)
}

// moduleDir holds that one module, since Load takes every module of a directory.
func moduleDir(tmp, name string) string {
	dir := filepath.Join(tmp, name)
	wasm, err := filepath.Abs("../../../modules/" + name + ".wasm")
	if err == nil {
		err = errors.Join(os.Mkdir(dir, 0o700), os.Symlink(wasm, filepath.Join(dir, name+".wasm")))
	}
	if err != nil {
		panic(err)
	}
	return dir
}

// buildProbe uses plain Go, which is faster to build: the probe only exercises the host.
func buildProbe(tmp, name string, flags ...string) string {
	dir := filepath.Join(tmp, name)
	args := append([]string{"build", "-buildmode=c-shared", "-o", filepath.Join(dir, "probe.wasm")}, flags...)
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = "testdata/probe"
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		panic("build the probe module: " + string(out))
	}
	return dir
}

type said struct{ room, text string }

func setup(t *testing.T) (*Host, *db.DB, models.Room, *[]said) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	room := models.Room{ID: "abc", Name: "Room", ServerPassword: "x", SeedName: "1", APVersion: "0.6.8",
		CreatedAt: time.Now()}
	if err := database.CreateRoom(room, nil); err != nil {
		t.Fatal(err)
	}
	var lines []said
	h := &Host{DB: database, Timeout: 5 * time.Second, EnabledByDefault: []string{"deathlink", "missing"}, Say: func(roomID, text string) bool {
		lines = append(lines, said{roomID, text})
		return true
	}}
	if err := h.Load(context.Background(), modulesDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(context.Background()) })
	return h, database, room, &lines
}

// setupProbe loads the probe alone, enabled in a room with two slots.
func setupProbe(t *testing.T, settings map[string]string) (*Host, *db.DB, models.Room, *[]said) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	room := models.Room{ID: "abc", Name: "Room", ServerPassword: "x", SeedName: "1", APVersion: "0.6.8",
		CreatedAt: time.Now()}
	slots := []models.Slot{{Slot: 1, Name: "Alice", Game: "A Link to the Past", Type: "player"},
		{Slot: 2, Name: "Bob", Game: "Hollow Knight", Type: "player"}}
	if err := database.CreateRoom(room, slots); err != nil {
		t.Fatal(err)
	}
	var lines []said
	h := &Host{DB: database, Timeout: 5 * time.Second, Settings: map[string]map[string]string{"probe": settings},
		Say: func(roomID, text string) bool {
			lines = append(lines, said{roomID, text})
			return true
		},
		Describe: func(_ context.Context, ev models.Event) ([]Part, error) {
			return []Part{{Text: "Alice", Class: "player", Slot: 1}, {Text: " sent "},
				{Text: "Hookshot", Class: "item progression", Slot: 2}, {Text: " to "},
				{Text: "Bob", Class: "player", Slot: 2}}, nil
		}}
	if err := h.Load(context.Background(), probeDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(context.Background()) })
	if err := h.Enable(context.Background(), room, "probe"); err != nil {
		t.Fatal(err)
	}
	return h, database, room, &lines
}

// probeKV reads back what the probe stored under key.
func probeKV(t *testing.T, h *Host, room models.Room, key string) string {
	t.Helper()
	_, resp, err := h.Route(context.Background(), room, "probe", Request{Method: "GET", Path: "/kv/" + key})
	if err != nil {
		t.Fatal(err)
	}
	return resp.HTML
}

func addEvent(t *testing.T, database *db.DB, typ, payload string) models.Event {
	t.Helper()
	ev := models.Event{RoomID: "abc", Time: time.UnixMilli(1_700_000_000_000), Type: typ, Payload: []byte(payload)}
	id, err := database.AddEvent(ev)
	if err != nil {
		t.Fatal(err)
	}
	ev.ID = id
	return ev
}

func TestEventsCarryNames(t *testing.T) {
	h, database, room, lines := setupProbe(t, map[string]string{"say": "1"})
	h.Dispatch(context.Background(), room, addEvent(t, database, "ItemSend", `{"cmd":"PrintJSON","type":"ItemSend"}`))

	var in struct {
		Room  Room `json:"room"`
		Event struct {
			Text  string `json:"text"`
			Parts []Part `json:"parts"`
		} `json:"event"`
	}
	if err := json.Unmarshal([]byte(probeKV(t, h, room, "event")), &in); err != nil {
		t.Fatal(err)
	}
	if in.Event.Text != "Alice sent Hookshot to Bob" || len(in.Event.Parts) != 5 || in.Event.Parts[2].Slot != 2 {
		t.Errorf("event = %+v", in.Event)
	}
	if len(in.Room.Slots) != 2 || in.Room.Slots[1] != (Slot{Slot: 2, Name: "Bob", Game: "Hollow Knight", Type: "player"}) {
		t.Errorf("slots = %+v", in.Room.Slots)
	}
	if len(*lines) != 1 || (*lines)[0].text != "Alice sent Hookshot to Bob" {
		t.Errorf("said = %v", *lines)
	}
}

func deathlink(t *testing.T, database *db.DB, source, cause string) models.Event {
	t.Helper()
	ev := models.Event{RoomID: "abc", Time: time.UnixMilli(1_700_000_000_000), Type: "DeathLink",
		Payload: []byte(`{"cmd":"Bounced","tags":["DeathLink"],"data":{"source":"` + source + `","cause":"` + cause + `"}}`)}
	id, err := database.AddEvent(ev)
	if err != nil {
		t.Fatal(err)
	}
	ev.ID = id
	return ev
}

func TestDeathlinkCounter(t *testing.T) {
	h, database, room, lines := setup(t)
	ctx := context.Background()
	if len(h.Modules()) != 1 || h.Modules()[0].ID != "deathlink" || !h.Modules()[0].Panel {
		t.Fatalf("modules = %+v", h.Modules())
	}

	deathlink(t, database, "Bob", "Bob fell in a pit")
	deathlink(t, database, "Alice", "")
	if err := h.Enable(ctx, room, "deathlink"); err != nil {
		t.Fatal(err)
	}
	if len(*lines) != 0 {
		t.Errorf("the replay talked in the room: %v", *lines)
	}

	h.Dispatch(ctx, room, deathlink(t, database, "Bob", "Bob met a spike"))
	if len(*lines) != 1 || (*lines)[0] != (said{"abc", "Bob's 2nd death (3 in this room)"}) {
		t.Errorf("said = %v", *lines)
	}

	panels := h.Panels(ctx, room, Viewer{})
	if len(panels) != 1 || !strings.Contains(panels[0].HTML, "<td>Bob</td><td class=\"center\">2</td>") {
		t.Errorf("panels = %+v", panels)
	}

	_, resp, err := h.Route(ctx, room, "deathlink", Request{Method: "GET", Path: "/"})
	if err != nil || resp.Status != 200 || !strings.Contains(resp.HTML, "Bob met a spike") {
		t.Errorf("route = %+v, err %v", resp, err)
	}

	// Enabling again starts over from the log, rather than counting the same deaths twice.
	if err := h.Enable(ctx, room, "deathlink"); err != nil {
		t.Fatal(err)
	}
	if panels := h.Panels(ctx, room, Viewer{}); !strings.Contains(panels[0].HTML, "<td>Bob</td><td class=\"center\">2</td>") {
		t.Errorf("after a second enable: %s", panels[0].HTML)
	}

	if err := h.Disable(room.ID, "deathlink"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.Route(ctx, room, "deathlink", Request{Path: "/"}); !errors.Is(err, ErrNoSuchModule) {
		t.Errorf("route of a disabled module: err = %v", err)
	}
	h.Dispatch(ctx, room, deathlink(t, database, "Bob", ""))
	if len(*lines) != 1 {
		t.Errorf("a disabled module still talks: %v", *lines)
	}
}

func TestSayNeverRunsACommand(t *testing.T) {
	h, _, room, lines := setup(t)
	h.do(h.Modules()[0], room, action{Type: "say", Text: "//exit\nsecond line"})
	if len(*lines) != 1 || (*lines)[0].text != "exit second line" {
		t.Errorf("said = %v", *lines)
	}
}

func TestEnableDefaults(t *testing.T) {
	h, _, room, _ := setup(t)
	if err := h.EnableDefaults(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	enabled, err := h.Enabled(room.ID)
	if err != nil || len(enabled) != 1 || enabled[0].ID != "deathlink" {
		t.Errorf("enabled = %v, err %v", enabled, err)
	}
}

func TestReplayIsStreamed(t *testing.T) {
	h, database, room, lines := setup(t)
	// Over replaySlice's worth, so that the state also goes from one call to the next.
	const deaths = 8*logPage + 1
	for range deaths {
		deathlink(t, database, "Bob", "")
		addEvent(t, database, "Chat", `{}`)
	}
	before := h.Modules()[0].Stats().Calls
	if err := h.Enable(context.Background(), room, "deathlink"); err != nil {
		t.Fatal(err)
	}
	if calls := h.Modules()[0].Stats().Calls - before; calls < 2 || calls > deaths/10 {
		t.Errorf("%d calls to replay %d events", calls, deaths)
	}
	if html, err := h.Panel(context.Background(), room, "deathlink", Viewer{}); err != nil || !strings.Contains(html, fmt.Sprintf(`<td class="center">%d</td>`, deaths)) {
		t.Errorf("panel = %s, %v", html, err)
	}
	if len(*lines) != 0 {
		t.Errorf("the replay talked in the room: %v", *lines)
	}
}

// TestEnableDuringPlay enables twice at once, as a double click does, while deaths keep coming.
func TestEnableDuringPlay(t *testing.T) {
	h, database, room, _ := setup(t)
	ctx := context.Background()
	// Several batches, so that the replays are still running when the live deaths arrive.
	for range 3 * logPage {
		deathlink(t, database, "Bob", "")
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := h.Enable(ctx, room, "deathlink"); err != nil {
				t.Error(err)
			}
		})
	}
	const live = 100
	for range live {
		ev := deathlink(t, database, "Bob", "")
		wg.Go(func() { h.Dispatch(ctx, room, ev) })
		time.Sleep(2 * time.Millisecond)
	}
	wg.Wait()
	want := fmt.Sprintf(`<td class="center">%d</td>`, 3*logPage+live)
	if html, err := h.Panel(ctx, room, "deathlink", Viewer{}); err != nil || !strings.Contains(html, want) {
		t.Errorf("panel = %s, %v; want %s", html, err, want)
	}
}

func TestFailedReplayLeavesTheModuleOff(t *testing.T) {
	for mode, want := range map[string]string{"fail": "asked to fail", "ignore": "never called next_event"} {
		h, database, room, _ := setupProbe(t, map[string]string{"replay": mode})
		addEvent(t, database, "ItemSend", `{}`)
		if err := h.Enable(context.Background(), room, "probe"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", mode, err)
		}
		if enabled, err := h.Enabled(room.ID); err != nil || len(enabled) != 0 {
			t.Errorf("%s: enabled = %v, err %v", mode, enabled, err)
		}
	}
}

func TestLoadRefusesEventsWithoutOnEvents(t *testing.T) {
	h := &Host{Timeout: 5 * time.Second}
	if err := h.Load(context.Background(), noEventsDir); err == nil || !strings.Contains(err.Error(), "does not export on_events") {
		t.Errorf("err = %v", err)
	}
}

func TestCache(t *testing.T) {
	dir := t.TempDir()
	load := func() {
		t.Helper()
		h := &Host{Timeout: 5 * time.Second, CacheDir: dir}
		if err := h.Load(context.Background(), modulesDir); err != nil {
			t.Fatal(err)
		}
		h.Close(context.Background())
	}
	// Compiling writes an entry again, so an unchanged time means it was used.
	entries := func() map[string]time.Time {
		t.Helper()
		out := map[string]time.Time{}
		paths, err := filepath.Glob(filepath.Join(dir, "*", "*"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("entries = %v, %v", paths, err)
		}
		for _, p := range paths {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			out[p] = info.ModTime()
		}
		return out
	}
	load()
	first := entries()
	load()
	if second := entries(); !maps.Equal(first, second) {
		t.Errorf("the second load compiled again: %v, then %v", first, second)
	}
	for p := range first {
		if err := os.WriteFile(p, []byte("damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	load()
}

func TestNothingRunsAfterClose(t *testing.T) {
	h, database, room, lines := setupProbe(t, map[string]string{"say": "1"})
	h.Close(context.Background())
	h.Dispatch(context.Background(), room, addEvent(t, database, "ItemSend", `{}`))
	if len(*lines) != 0 {
		t.Errorf("a closed host still dispatched: %v", *lines)
	}
	if _, _, err := h.Route(context.Background(), room, "probe", Request{Path: "/"}); !errors.Is(err, errClosed) {
		t.Errorf("route after close: err = %v", err)
	}
}

func TestTick(t *testing.T) {
	h, _, room, lines := setupProbe(t, nil)
	if h.Modules()[0].Tick != minTick {
		t.Errorf("tick = %d, want it raised to %d", h.Modules()[0].Tick, minTick)
	}
	h.tick(context.Background(), h.Modules()[0], room.ID, time.UnixMilli(1_700_000_000_000))
	if got := probeKV(t, h, room, "tick"); !strings.Contains(got, `"now":1700000000000`) || !strings.Contains(got, `"name":"Bob"`) {
		t.Errorf("on_tick input = %s", got)
	}
	if len(*lines) != 1 || (*lines)[0].text != "tick" {
		t.Errorf("said = %v", *lines)
	}

	if err := h.Disable(room.ID, "probe"); err != nil {
		t.Fatal(err)
	}
	h.tick(context.Background(), h.Modules()[0], room.ID, time.Now())
	if len(*lines) != 1 {
		t.Errorf("a disabled module ticked: %v", *lines)
	}
}

func TestTileChanged(t *testing.T) {
	h, database, room, _ := setupProbe(t, nil)
	var changed []string
	h.TileChanged = func(roomID, module string) { changed = append(changed, roomID+"/"+module) }
	h.Dispatch(context.Background(), room, addEvent(t, database, "ItemSend", `{}`))
	if len(changed) != 1 || changed[0] != "abc/probe" {
		t.Errorf("an event the module stored changed %v", changed)
	}
	addEvent(t, database, "ItemSend", `{}`)
	changed = nil
	if err := h.Enable(context.Background(), room, "probe"); err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 {
		t.Errorf("a replay should change the tile once, at its end: %v", changed)
	}
}

func TestSend(t *testing.T) {
	for msg, want := range map[string]int{`{"n": 1}`: 1, "not JSON": 0} {
		h, database, room, _ := setupProbe(t, map[string]string{"send": msg})
		var sent []string
		h.Send = func(roomID, module string, data json.RawMessage) {
			sent = append(sent, roomID+"/"+module+" "+string(data))
		}
		h.Dispatch(context.Background(), room, addEvent(t, database, "ItemSend", `{}`))
		if err := h.Enable(context.Background(), room, "probe"); err != nil {
			t.Fatal(err)
		}
		if len(sent) != want || want == 1 && sent[0] != `abc/probe {"n": 1}` {
			t.Errorf("sending %s, outside and inside a replay, gave %q", msg, sent)
		}
	}
}

func TestRouteBody(t *testing.T) {
	h, _, room, _ := setupProbe(t, nil)
	_, resp, err := h.Route(context.Background(), room, "probe", Request{Method: "GET", Path: "/json"})
	if err != nil || resp != (Response{Status: 200, ContentType: "application/json", Body: "{}"}) {
		t.Errorf("response = %+v, %v", resp, err)
	}
}

func TestLocations(t *testing.T) {
	h, database, room, _ := setupProbe(t, nil)
	h.Locations = func(context.Context, string) (map[int]int, error) { return map[int]int{1: 40, 2: 7}, nil }
	slots := func(input string) []Slot {
		t.Helper()
		var in struct{ Room Room }
		if err := json.Unmarshal([]byte(input), &in); err != nil || len(in.Room.Slots) != 2 {
			t.Fatalf("input %s: %v", input, err)
		}
		return in.Room.Slots
	}
	html, err := h.Panel(context.Background(), room, "probe", Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	if got := slots(html); got[0].Locations != 40 || got[1].Locations != 7 {
		t.Errorf("panel got %+v", got)
	}
	h.Dispatch(context.Background(), room, addEvent(t, database, "ItemSend", `{}`))
	if got := slots(probeKV(t, h, room, "event")); got[0].Locations != 0 {
		t.Errorf("on_events got %+v", got)
	}
}

func TestRoomState(t *testing.T) {
	h, _, room, _ := setupProbe(t, nil)
	h.Running = func(string) bool { return true }
	h.Presence = func(string) map[int]Presence { return map[int]Presence{2: {Online: true, Goal: true}} }
	h.tick(context.Background(), h.Modules()[0], room.ID, time.Now())
	want := `{"running":true,"players":[{"slot":1,"online":false,"goal":false},{"slot":2,"online":true,"goal":true}]}`
	if got := probeKV(t, h, room, "state"); got != want {
		t.Errorf("room_state = %s, want %s", got, want)
	}
}

func TestViewer(t *testing.T) {
	h, _, room, _ := setupProbe(t, nil)
	panels := h.Panels(context.Background(), room, Viewer{Manager: true, Slots: []int{2}})
	if len(panels) != 1 || !strings.Contains(panels[0].HTML, `"viewer":{"manager":true,"slots":[2]}`) {
		t.Errorf("panel input = %+v", panels)
	}
	_, resp, err := h.Route(context.Background(), room, "probe", Request{Method: "GET", Path: "/", Viewer: Viewer{}})
	if err != nil || !strings.Contains(resp.HTML, `"viewer":{"manager":false,`) {
		t.Errorf("route input = %s, err %v", resp.HTML, err)
	}
}

func TestStats(t *testing.T) {
	h, _, room, _ := setupProbe(t, nil)
	before := h.Modules()[0].Stats()
	if _, _, err := h.Route(context.Background(), room, "probe", Request{Path: "/fail"}); err == nil {
		t.Fatal("the failing route did not fail")
	}
	st := h.Modules()[0].Stats()
	if st.Calls != before.Calls+1 || st.Failures != 1 || len(st.Errors) != 1 ||
		st.Errors[0].Room != "abc" || st.Errors[0].Export != "handle_route" || !strings.Contains(st.Errors[0].Err, "asked to fail") {
		t.Errorf("stats = %+v", st)
	}
}
