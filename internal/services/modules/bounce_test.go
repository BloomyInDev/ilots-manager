package modules

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

const deathBounce = `{"cmd":"Bounce","tags":["DeathLink"],"data":{"source":"Bob","cause":"Bob fell in a pit"}}`

// bounceHost loads one copy of the probe per settings entry, under that ID, all enabled in room abc.
func bounceHost(t *testing.T, settings map[string]map[string]string, override map[string]Policy) *Host {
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
	h := &Host{DB: database, Timeout: 5 * time.Second, BounceTimeout: 200 * time.Millisecond, Settings: settings,
		BounceFailure: override}
	if err := h.Load(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(context.Background()) })
	for id := range settings {
		if err := h.Enable(context.Background(), room, id); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func via(t *testing.T, packet json.RawMessage) []string {
	t.Helper()
	var p struct {
		Cmd  string `json:"cmd"`
		Data struct {
			Via []string `json:"via"`
		} `json:"data"`
	}
	if err := json.Unmarshal(packet, &p); err != nil {
		t.Fatal(err)
	}
	if p.Cmd != "Bounce" {
		t.Errorf("cmd = %q", p.Cmd)
	}
	return p.Data.Via
}

func TestBounceChain(t *testing.T) {
	h := bounceHost(t, map[string]map[string]string{
		"a": {"bounce_tags": "DeathLink", "mark": "a"},
		"b": {"bounce_tags": "RingLink,DeathLink", "mark": "b"},
		"c": {"bounce_tags": "RingLink", "mark": "c"},
	}, nil)
	out, ok := h.TransformBounce(context.Background(), "abc", 2, json.RawMessage(deathBounce))
	if got := via(t, out); !ok || !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("via = %v, ok %v", got, ok)
	}

	room, err := h.DB.Room("abc")
	if err != nil {
		t.Fatal(err)
	}
	_, resp, err := h.Route(context.Background(), room, "b", Request{Method: "GET", Path: "/kv/bounce"})
	if err != nil {
		t.Fatal(err)
	}
	var in bounceInput
	if err := json.Unmarshal([]byte(resp.HTML), &in); err != nil {
		t.Fatal(err)
	}
	if in.Slot != 2 || len(in.Room.Slots) != 2 || in.Room.Base != "/rooms/abc/m/b" {
		t.Errorf("input = %+v", in)
	}

	untagged := json.RawMessage(`{"cmd":"Bounce","games":["B"],"data":{}}`)
	if out, ok := h.TransformBounce(context.Background(), "abc", 2, untagged); !ok || string(out) != string(untagged) {
		t.Errorf("an untagged bounce came out as %s", out)
	}
}

func TestBounceOnlyInEnablingRooms(t *testing.T) {
	h := bounceHost(t, map[string]map[string]string{"a": {"bounce_tags": "DeathLink", "mark": "a"}}, nil)
	if err := h.Disable("abc", "a"); err != nil {
		t.Fatal(err)
	}
	if out, ok := h.TransformBounce(context.Background(), "abc", 2, json.RawMessage(deathBounce)); !ok || string(out) != deathBounce {
		t.Errorf("a disabled module changed the bounce: %s", out)
	}
}

func TestBounceDrop(t *testing.T) {
	h := bounceHost(t, map[string]map[string]string{
		"a": {"bounce_tags": "DeathLink", "bounce": "drop"},
		"b": {"bounce_tags": "DeathLink", "mark": "b"},
	}, nil)
	if _, ok := h.TransformBounce(context.Background(), "abc", 2, json.RawMessage(deathBounce)); ok {
		t.Error("a dropped bounce went through")
	}
}

func TestBounceStaysABounce(t *testing.T) {
	h := bounceHost(t, map[string]map[string]string{"a": {"bounce_tags": "DeathLink", "bounce": "say", "mark": "a"}}, nil)
	out, ok := h.TransformBounce(context.Background(), "abc", 2, json.RawMessage(deathBounce))
	if got := via(t, out); !ok || !slices.Equal(got, []string{"a"}) {
		t.Errorf("via = %v, ok %v", got, ok)
	}
}

func TestBounceFailurePolicy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings map[string]string
		override map[string]Policy
		through  bool
	}{
		{"default is open", map[string]string{"bounce": "fail"}, nil, true},
		{"manifest closed", map[string]string{"bounce": "fail", "bounce_failure": "closed"}, nil, false},
		{"config overrides manifest", map[string]string{"bounce": "fail", "bounce_failure": "closed"},
			map[string]Policy{"a": FailOpen}, true},
		{"timeout is a failure", map[string]string{"bounce": "hang", "bounce_failure": "closed"}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.settings["bounce_tags"] = "DeathLink"
			h := bounceHost(t, map[string]map[string]string{
				"a": tc.settings,
				"b": {"bounce_tags": "DeathLink", "mark": "b"},
			}, tc.override)
			start := time.Now()
			out, ok := h.TransformBounce(context.Background(), "abc", 2, json.RawMessage(deathBounce))
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("took %v", took)
			}
			if ok != tc.through {
				t.Fatalf("through = %v, want %v", ok, tc.through)
			}
			if ok && !slices.Equal(via(t, out), []string{"b"}) {
				t.Errorf("the next module got %s", out)
			}
		})
	}
}
