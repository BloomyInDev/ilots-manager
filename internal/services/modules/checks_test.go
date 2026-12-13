package modules

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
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
	h := &Host{DB: database, Timeout: 5 * time.Second}
	if err := h.Load(ctx, checksDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(ctx) })
	if err := h.Enable(ctx, room, "checks"); err != nil {
		t.Fatal(err)
	}
	panel := func(slots ...int) string {
		t.Helper()
		html, err := h.Panel(ctx, room, "checks", Viewer{Slots: slots})
		if err != nil {
			t.Fatal(err)
		}
		return html
	}
	if got := panel(); !strings.Contains(got, "No checks yet.") {
		t.Errorf("empty panel = %s", got)
	}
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

	got := panel()
	for _, want := range []string{"Alice <strong>5</strong>", "Bob <strong>2</strong>", "Dec 9 20:00",
		"Busiest hour: <time datetime=\"2026-12-10T01:01:00Z\">", "<strong>4 checks</strong> <span class=\"muted\">(Alice 3, Bob 1)</span>"} {
		if !strings.Contains(got, want) {
			t.Errorf("panel lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Link") {
		t.Errorf("an item link group is drawn: %s", got)
	}
	if n := strings.Count(got, `class="gap"`); n != 2 {
		t.Errorf("%d gaps, want the sleep and the lost tracker", n)
	}
	alice := regexp.MustCompile(`<path class="line" stroke="var\(--c0\)" d="([^"]*)"`).FindStringSubmatch(got)
	if alice == nil || strings.Count(alice[1], "M") != 3 {
		t.Errorf("Alice's line should be three runs, one per recorded stretch: %v", alice)
	}

	if mine := panel(2); !strings.Contains(mine, `checks-ot claimed`) || !strings.Contains(mine, `<path class="line mine" stroke="var(--c1)"`) {
		t.Errorf("Bob's claimed line is not emphasized: %s", mine)
	}
}
