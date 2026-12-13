package modules

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

func TestGeneralCommands(t *testing.T) {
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
		{Slot: 2, Name: "Bob the Builder", Game: "Platformer", Type: "player"},
		{Slot: 3, Name: "Carol", Game: "Puzzle", Type: "player"},
		{Slot: 4, Name: "alice", Game: "Puzzle", Type: "player"},
		{Slot: 5, Name: "Link", Game: "Open World", Type: "group"},
	}); err != nil {
		t.Fatal(err)
	}
	presence := map[int]Presence{}
	h := &Host{DB: database, Timeout: 5 * time.Second, Presence: func(string) map[int]Presence { return presence }}
	if err := h.Load(ctx, commandsDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(ctx) })
	if err := h.Enable(ctx, room, "commands"); err != nil {
		t.Fatal(err)
	}
	ask := func(text string, want ...string) {
		t.Helper()
		answer := h.Command(room.ID, 1, text)
		if answer == nil {
			t.Fatalf("%s went on to MultiServer", text)
		}
		if got := answer(ctx); !slices.Equal(got, want) {
			t.Errorf("%s replied %q, want %q", text, got, want)
		}
	}
	ask("!goals", "Nobody has reached their goal yet.")
	ask("!session", "Nothing is recorded for this room yet.")
	ask("!last Carol", "Carol hasn't sent a check yet, offline now.")

	// Half a minute over, so that no answer changes while the test runs.
	t0 := time.Now().Add(-50*time.Hour - 30*time.Second)
	add := func(at time.Duration, typ, payload string) {
		t.Helper()
		ev := models.Event{RoomID: "abc", Time: t0.Add(at), Type: typ, Payload: []byte(payload)}
		if ev.ID, err = database.AddEvent(ev); err != nil {
			t.Fatal(err)
		}
		h.Dispatch(ctx, room, ev)
	}
	check := func(at time.Duration, finder, receiver int) {
		t.Helper()
		add(at, "ItemSend", fmt.Sprintf(`{"type":"ItemSend","receiving":%d,"item":{"item":1,"location":2,"player":%d,"flags":0}}`, receiver, finder))
	}
	of := func(slot int) string { return fmt.Sprintf(`{"team":0,"slot":%d}`, slot) }

	add(0, "RoomWake", `{}`)
	check(10*time.Minute, 2, 1)
	check(20*time.Minute, 3, 2)
	add(time.Hour, "RoomSleep", `{}`)
	add(40*time.Hour, "RoomWake", `{}`)
	// Awake for 1h, then 30m, less a 10m gap.
	gap := fmt.Sprintf(`{"from":%d,"to":%d}`, t0.Add(40*time.Hour+10*time.Minute).UnixMilli(), t0.Add(40*time.Hour+20*time.Minute).UnixMilli())
	add(40*time.Hour+20*time.Minute, "ObserverGap", gap)
	add(40*time.Hour+30*time.Minute, "Goal", of(2))
	add(40*time.Hour+30*time.Minute, "Collect", of(2))
	check(40*time.Hour+30*time.Minute, 3, 2)
	add(40*time.Hour+30*time.Minute, "Release", of(2))
	check(40*time.Hour+30*time.Minute, 2, 1)
	// No RoomSleep: the server crashed, last seen at 41h.
	check(41*time.Hour, 1, 3)
	add(47*time.Hour, "RoomWake", `{}`)
	add(47*time.Hour+5*time.Minute, "Goal", of(1))
	presence = map[int]Presence{1: {Goal: true}, 2: {Online: true, Goal: true}, 4: {Goal: true}, 5: {Online: true}}

	all := func() {
		t.Helper()
		ask("!left", "Still playing: 1 of 4", "Carol (Puzzle)")
		ask("!goals", "Goals, by time the room was awake:", "1. Bob the Builder: 1h 20m", "2. Alice: 1h 55m",
			"alice: time not recorded")
		ask("!last  bob the BUILDER ", "Bob the Builder last sent a check 2d 1h ago, online now.")
		ask("!last Carol", "Carol last sent a check 2d 1h ago, offline now.")
		ask("!last Alice", "Alice last sent a check 9h 0m ago, offline now.")
		ask("!last alice", "alice hasn't sent a check yet, offline now.")
		ask("!last", "Usage: !last <player>")
		ask("!last Link", `No player is named "Link". Usage: !last <player>`)
		ask("!session", "Awake for 3h 0m.",
			"First opened 2d 2h ago, on "+t0.UTC().Format("Jan 2 2006 15:04 UTC")+".")
	}
	all()
	if err := h.Enable(ctx, room, "commands"); err != nil {
		t.Fatal(err)
	}
	t.Log("same answers after a replay")
	all()

	for slot := range 4 {
		presence[slot+1] = Presence{Goal: true}
	}
	ask("!left", "Everyone has reached their goal.")
}
