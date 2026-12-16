package modules

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

func TestHelpers(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	room := models.Room{ID: "abc", Name: "Room", ServerPassword: "x", SeedName: "1", APVersion: "0.6.8",
		CreatedAt: time.Now()}
	if err := database.CreateRoom(room, []models.Slot{
		{Slot: 1, Name: "Alice", Game: "A", Type: "player"},
		{Slot: 2, Name: "Bob", Game: "B", Type: "player"},
		{Slot: 3, Name: "Carol", Game: "B", Type: "player"},
		{Slot: 4, Name: "Links", Game: "B", Type: "group"},
	}); err != nil {
		t.Fatal(err)
	}
	h := &Host{DB: database, Timeout: 5 * time.Second}
	if err := h.Load(ctx, helpersDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(ctx) })
	if err := h.Enable(ctx, room, "helpers"); err != nil {
		t.Fatal(err)
	}
	showWith := func(query map[string][]string, slots ...int) string {
		t.Helper()
		_, resp, err := h.Route(ctx, room, "helpers", Request{Method: "GET", Path: "/",
			Query: query, Viewer: Viewer{Slots: slots}})
		if err != nil || resp.Status != 200 {
			t.Fatalf("page: %d, %v", resp.Status, err)
		}
		return resp.HTML
	}
	show := func(view string, slots ...int) string {
		t.Helper()
		return showWith(map[string][]string{"show": {view}}, slots...)
	}
	send := func(from, to, flags int) {
		h.Dispatch(ctx, room, addEvent(t, database, "ItemSend", fmt.Sprintf(
			`{"type":"ItemSend","receiving":%d,"item":{"item":1,"location":2,"player":%d,"flags":%d}}`, to, from, flags)))
	}
	slotEvent := func(typ string, slot int) {
		h.Dispatch(ctx, room, addEvent(t, database, typ, fmt.Sprintf(`{"type":%q,"team":0,"slot":%d}`, typ, slot)))
	}
	if got := show(""); !strings.Contains(got, "Nobody has sent anyone an item yet.") {
		t.Errorf("empty page = %s", got)
	}

	send(1, 2, 0)
	send(1, 2, 1)
	send(1, 4, 0)
	send(2, 1, 0)
	send(1, 1, 1)
	send(1, 3, 4)
	slotEvent("Release", 2)
	send(2, 1, 1)
	send(2, 3, 0)
	send(2, 3, 4)
	slotEvent("Collect", 1)
	send(3, 1, 0)
	send(3, 2, 0)

	check := func(stage string) {
		t.Helper()
		got := show("", 1)
		for _, want := range []string{
			`<tr class="mine"><th class="who" scope="row">Alice<span class="you">you</span></th>`,
			`title="Alice to Bob: 2 items">2</td>`, `title="Alice to Links: 1 item">1</td>`,
			`title="Bob to Alice: 1 item">1</td>`, `title="Carol to Bob: 1 item">1</td>`,
			`Top helper: <strong>Alice</strong>, 3 items`, `counts once. 3 items sent by a release or a collect`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: page lacks %s:\n%s", stage, want, got)
			}
		}
		if strings.Contains(got, "to Carol") || strings.Contains(got, `scope="row">Links`) {
			t.Errorf("%s: a trap was counted, or a group sends:\n%s", stage, got)
		}
	}
	checkTraps := func(stage string) {
		t.Helper()
		got := show("traps")
		if !strings.Contains(got, `title="Alice to Carol: 1 trap">1</td>`) || !strings.Contains(got, "Top trapper: <strong>Alice</strong>, 1 trap") ||
			!strings.Contains(got, "1 trap sent by a release") || strings.Contains(got, "to Bob") {
			t.Errorf("%s: traps page = %s", stage, got)
		}
	}
	checkBulk := func(stage string) {
		t.Helper()
		items := showWith(map[string][]string{"bulk": {"1"}})
		for _, want := range []string{
			`title="Alice to Bob: 2 items">2</td>`, `title="Bob to Alice: 2 items">2</td>`,
			`title="Bob to Carol: 1 item">1</td>`, `title="Carol to Alice: 1 item">1</td>`,
			`Top helpers: <strong>Alice, Bob</strong>, 3 items each`, `3 items sent by a release or a collect included`,
			`name="bulk" value="1" checked`, `/?bulk=1&amp;show=traps"`,
		} {
			if !strings.Contains(items, want) {
				t.Errorf("%s: page with the releases lacks %s:\n%s", stage, want, items)
			}
		}
		traps := showWith(map[string][]string{"show": {"traps"}, "bulk": {"1"}})
		if !strings.Contains(traps, `title="Bob to Carol: 1 trap">1</td>`) || !strings.Contains(traps, `name="show" value="traps"`) {
			t.Errorf("%s: traps page with the releases = %s", stage, traps)
		}
	}
	check("live")
	checkTraps("live")
	checkBulk("live")
	if err := h.Enable(ctx, room, "helpers"); err != nil {
		t.Fatal(err)
	}
	check("replayed")
	checkTraps("replayed")
	checkBulk("replayed")

	panels := h.Panels(ctx, room, Viewer{})
	if len(panels) != 1 || !strings.Contains(panels[0].HTML, "Top helpers") {
		t.Errorf("panel without the ranking: %+v", panels)
	}
}
