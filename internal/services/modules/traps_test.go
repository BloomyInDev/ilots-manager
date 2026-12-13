package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

func itemSend(t *testing.T, database *db.DB, receiving int, item string, flags int) models.Event {
	t.Helper()
	return addEvent(t, database, "ItemSend", fmt.Sprintf(
		`{"cmd":"PrintJSON","type":"ItemSend","receiving":%d,"item":{"item":1,"location":2,"player":1,"flags":%d},"name":%q}`,
		receiving, flags, item))
}

func TestTrapCounter(t *testing.T) {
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
		{Slot: 3, Name: "Link", Game: "A", Type: "group"},
	}); err != nil {
		t.Fatal(err)
	}
	h := &Host{DB: database, Timeout: 5 * time.Second,
		Describe: func(_ context.Context, ev models.Event) ([]Part, error) {
			var p struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(ev.Payload, &p)
			return []Part{{Text: "Alice", Class: "player", Slot: 1}, {Text: " sent "},
				{Text: p.Name, Class: "item trap", Slot: 2}}, nil
		}}
	if err := h.Load(ctx, trapsDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(ctx) })

	itemSend(t, database, 2, "Ice Trap", 4)
	itemSend(t, database, 2, "Ice Trap", 4|1)
	itemSend(t, database, 2, "Hookshot", 1)
	if h.Command(room.ID, 1, "!traps") != nil {
		t.Error("!traps answered in a room without the module")
	}
	if err := h.Enable(ctx, room, "traps"); err != nil {
		t.Fatal(err)
	}
	h.Dispatch(ctx, room, itemSend(t, database, 1, "Bomb Trap", 4))
	h.Dispatch(ctx, room, itemSend(t, database, 2, "Bee Trap", 4))

	panels := h.Panels(ctx, room, Viewer{Slots: []int{1}})
	if len(panels) != 1 {
		t.Fatalf("panels = %+v", panels)
	}
	got := panels[0].HTML
	for _, want := range []string{
		`<tr><td>Bob</td><td class="center">3</td><td class="center">0</td><td class="muted">Ice Trap ×2, Bee Trap</td></tr>`,
		// Alice's own Bomb Trap is received but not sent.
		`<tr class="mine"><td>Alice<span class="you">you</span></td><td class="center">1</td><td class="center">3</td>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("panel lacks %s:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Hookshot") {
		t.Errorf("a non-trap was counted:\n%s", got)
	}
	if strings.Index(got, "Bob") > strings.Index(got, "Alice") {
		t.Errorf("not sorted by received:\n%s", got)
	}

	h.Dispatch(ctx, room, itemSend(t, database, 3, "Ice Trap", 4))
	replies := h.Command(room.ID, 1, "!traps")(ctx)
	if want := []string{"Bob: 3 received, 0 sent", "Alice: 1 received, 4 sent"}; !slices.Equal(replies, want) {
		t.Errorf("!traps replied %q, want %q", replies, want)
	}
}
