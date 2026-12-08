package modules

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

var modulesDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ilots-modules")
	if err != nil {
		panic(err)
	}
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", filepath.Join(dir, "deathlink.wasm"), ".")
	cmd.Dir = "../../../modules/deathlink"
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		panic("build the deathlink module: " + string(out))
	}
	modulesDir = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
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

	panels := h.Panels(ctx, room)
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
	if panels := h.Panels(ctx, room); !strings.Contains(panels[0].HTML, "<td>Bob</td><td class=\"center\">2</td>") {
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
