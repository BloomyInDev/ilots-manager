package modules

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

func TestDeathlinkGroups(t *testing.T) {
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
		{Slot: 3, Name: "Carol", Game: "Open World", Type: "player"},
		{Slot: 4, Name: "Link", Game: "Open World", Type: "group"},
		{Slot: 5, Name: "Dave", Game: "Puzzle", Type: "player"},
	}); err != nil {
		t.Fatal(err)
	}
	h := &Host{DB: database, Timeout: 5 * time.Second, BounceTimeout: time.Second}
	if err := h.Load(ctx, dlgroupsDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(ctx) })
	if err := h.Enable(ctx, room, "dlgroups"); err != nil {
		t.Fatal(err)
	}
	if p, from := h.policy(h.Modules()[0]); p != FailClosed || from != "manifest" {
		t.Errorf("policy = %s from %s", p, from)
	}

	targets := func(slot int) ([]int, string) {
		t.Helper()
		out, ok := h.TransformBounce(ctx, "abc", slot, json.RawMessage(deathBounce))
		if !ok {
			t.Fatal("dropped")
		}
		var p struct {
			Slots    []int  `json:"slots"`
			Operator string `json:"operator"`
		}
		if err := json.Unmarshal(out, &p); err != nil {
			t.Fatal(err)
		}
		return p.Slots, p.Operator
	}
	if slots, _ := targets(1); slots != nil {
		t.Errorf("with no groups, targets = %v", slots)
	}

	post := func(manager bool, form map[string][]string) Response {
		t.Helper()
		_, resp, err := h.Route(ctx, room, "dlgroups", Request{Method: "POST", Path: "/", Form: form,
			Viewer: Viewer{Manager: manager}})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	form := map[string][]string{"group:1": {" friends "}, "group:5": {"friends"}, "group:4": {"friends"},
		"group:2": {""}}
	if resp := post(false, form); resp.Status != 403 {
		t.Errorf("a visitor changed the groups: %d", resp.Status)
	}
	if resp := post(true, form); resp.Status != 200 || !strings.Contains(resp.HTML, `value="friends"`) {
		t.Errorf("save = %+v", resp)
	}

	// Link is an item link group, not a player: naming a group for it is ignored.
	if slots, op := targets(1); !slices.Equal(slots, []int{1, 5}) || op != "and" {
		t.Errorf("from Alice: %v %s", slots, op)
	}
	if slots, _ := targets(2); !slices.Equal(slots, []int{2, 3}) {
		t.Errorf("from Bob: %v", slots)
	}
	if _, ok := h.TransformBounce(ctx, "abc", 9, json.RawMessage(deathBounce)); ok {
		t.Error("a bounce from an unknown slot went through a closed module")
	}

	panels := h.Panels(ctx, room, Viewer{})
	if len(panels) != 1 || !strings.Contains(panels[0].HTML, "<td>friends</td><td>Alice, Dave</td>") ||
		!strings.Contains(panels[0].HTML, "<td>Everyone else</td><td>Bob, Carol</td>") {
		t.Errorf("panel = %+v", panels)
	}
	_, resp, err := h.Route(ctx, room, "dlgroups", Request{Method: "GET", Path: "/"})
	if err != nil || strings.Contains(resp.HTML, "<input") || !strings.Contains(resp.HTML, "<td>Dave</td><td>Puzzle</td><td>friends</td>") {
		t.Errorf("visitor page = %+v, err %v", resp, err)
	}
}
