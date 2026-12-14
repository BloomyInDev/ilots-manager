package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

func TestChecksOverTime(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	room := models.Room{ID: "abc", Name: "Room", ServerPassword: "x", SeedName: "1", APVersion: "0.6.8",
		CreatedAt: time.Now()}
	if err := database.CreateRoom(room, []models.Slot{
		{Slot: 1, Name: "Alice", Game: "Open World", Type: "player"},
		{Slot: 2, Name: "Bob", Game: "Platformer", Type: "player"},
		{Slot: 3, Name: "Link", Game: "Open World", Type: "group"},
	}); err != nil {
		t.Fatal(err)
	}
	h := &Host{DB: database, Timeout: 5 * time.Second,
		Locations: func(context.Context, string) (map[int]int, error) { return map[int]int{1: 40, 2: 60}, nil }}
	if err := h.Load(ctx, checksDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(ctx) })
	if err := h.Enable(ctx, room, "checks"); err != nil {
		t.Fatal(err)
	}
	type player struct {
		Slot   int
		Name   string
		Total  int
		Mine   bool
		Checks []int64
	}
	var chart struct {
		N        int
		Sessions []struct {
			S, E int64
			O    bool
		}
		Players []player
	}
	load := func(slots ...int) {
		t.Helper()
		_, resp, err := h.Route(ctx, room, "checks", Request{Method: "GET", Path: "/data", Viewer: Viewer{Slots: slots}})
		if err == nil {
			err = json.Unmarshal([]byte(resp.Body), &chart)
		}
		if err != nil || resp.ContentType != "application/json" {
			t.Fatalf("data = %+v, %v", resp, err)
		}
	}
	if html, err := h.Panel(ctx, room, "checks", Viewer{}); err != nil || !strings.Contains(html, `<checks-chart src="/rooms/abc/m/checks/data">`) {
		t.Errorf("panel = %s, %v", html, err)
	}
	urls := h.Modules()[0].ScriptURLs()
	if len(urls) != 2 || !strings.HasSuffix(urls[0], "/chart.umd.min.js") || !strings.HasSuffix(urls[1], "/checks.js") {
		t.Errorf("scripts = %v", urls)
	}
	if load(); chart.N != 0 || len(chart.Sessions) != 0 || len(chart.Players) != 2 {
		t.Errorf("empty chart = %+v", chart)
	}
	var sent []string
	h.Send = func(_, _ string, data json.RawMessage) { sent = append(sent, string(data)) }
	checks := func(want ...string) {
		t.Helper()
		if got := h.Command(room.ID, 1, "!checks")(ctx); !slices.Equal(got, want) {
			t.Errorf("!checks replied %q, want %q", got, want)
		}
	}
	checks("No checks yet.")

	t0 := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	add := func(at time.Duration, typ, payload string) {
		t.Helper()
		ev := models.Event{RoomID: "abc", Time: t0.Add(at), Type: typ, Payload: []byte(payload)}
		if ev.ID, err = database.AddEvent(ev); err != nil {
			t.Fatal(err)
		}
		h.Dispatch(ctx, room, ev)
	}
	check := func(at time.Duration, slot int) {
		add(at, "ItemSend", fmt.Sprintf(`{"cmd":"PrintJSON","type":"ItemSend","receiving":2,"item":{"item":1,"location":%d,"player":%d,"flags":0}}`, at, slot))
	}
	add(0, "RoomWake", `{}`)
	check(time.Minute, 1)
	check(2*time.Minute, 1)
	check(3*time.Minute, 2)
	checks("Checks in this room: 3", "Alice: 2", "Bob: 1")
	add(10*time.Minute, "RoomSleep", `{}`)
	add(5*time.Hour, "RoomWake", `{}`)
	for range 3 {
		check(5*time.Hour+time.Minute, 1)
	}
	gap := fmt.Sprintf(`{"from":%d,"to":%d}`, t0.Add(5*time.Hour+10*time.Minute).UnixMilli(), t0.Add(5*time.Hour+40*time.Minute).UnixMilli())
	add(5*time.Hour+40*time.Minute, "ObserverGap", gap)
	check(5*time.Hour+45*time.Minute, 2)
	h.tick(ctx, h.Modules()[0], room.ID, t0.Add(6*time.Hour))

	load(2)
	ms := func(at time.Duration) int64 { return t0.Add(at).UnixMilli() }
	alice, bob := chart.Players[0], chart.Players[1]
	if chart.N != 7 || alice.Name != "Alice" || alice.Total != 40 || alice.Mine || len(alice.Checks) != 5 || alice.Checks[0] != ms(time.Minute) {
		t.Errorf("n = %d, alice = %+v", chart.N, alice)
	}
	if bob.Total != 60 || !bob.Mine || len(bob.Checks) != 2 {
		t.Errorf("bob = %+v", bob)
	}
	// The sleep and the lost tracker cut the log in three; the last one runs to the tick.
	if len(chart.Sessions) != 3 || chart.Sessions[0].E != ms(10*time.Minute) || chart.Sessions[1].E != ms(5*time.Hour+10*time.Minute) ||
		chart.Sessions[2].S != ms(5*time.Hour+40*time.Minute) || chart.Sessions[2].E != ms(6*time.Hour) || !chart.Sessions[2].O {
		t.Errorf("sessions = %+v", chart.Sessions)
	}

	want := []string{`{"reload":true}`, fmt.Sprintf(`{"n":1,"slot":1,"t":%d}`, ms(time.Minute))}
	if len(sent) != 12 || !slices.Equal(sent[:2], want) || sent[11] != fmt.Sprintf(`{"now":%d}`, ms(6*time.Hour)) {
		t.Errorf("sent %d messages: %v", len(sent), sent)
	}

	live := chart
	if err := h.Enable(ctx, room, "checks"); err != nil {
		t.Fatal(err)
	}
	h.tick(ctx, h.Modules()[0], room.ID, t0.Add(6*time.Hour))
	chart.Sessions, chart.Players = nil, nil
	if load(2); !reflect.DeepEqual(chart, live) {
		t.Errorf("replayed chart = %+v, want %+v", chart, live)
	}
}
