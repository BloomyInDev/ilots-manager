package modules

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAssets(t *testing.T) {
	h, database, room, _ := setupProbe(t, map[string]string{"scripts": "probe.js"})
	urls := h.Modules()[0].ScriptURLs()
	if len(urls) != 1 {
		t.Fatalf("scripts = %v", urls)
	}
	parts := strings.Split(urls[0], "/") // "", modules, probe, hash, probe.js
	if len(parts) != 5 || parts[2] != "probe" || len(parts[3]) != 12 {
		t.Fatalf("script URL = %s", urls[0])
	}
	js, ok := h.Asset("probe", parts[3], "probe.js")
	if !ok || !strings.HasPrefix(js.Type, "text/javascript") || len(js.Data) != 900 || js.Gzip == nil {
		t.Errorf("probe.js = %v, %q, %d bytes, %d gzipped", ok, js.Type, len(js.Data), len(js.Gzip))
	}
	if css, ok := h.Asset("probe", parts[3], "tiny.css"); !ok || css.Gzip != nil {
		t.Errorf("tiny.css = %v, %+v", ok, css)
	}
	if _, ok := h.Asset("probe", "old", "probe.js"); ok {
		t.Error("an old hash still serves the file")
	}

	var changed int
	h.TileChanged = func(string, string) { changed++ }
	h.Dispatch(context.Background(), room, addEvent(t, database, "ItemSend", `{}`))
	if changed != 0 {
		t.Error("kv_set refreshed the box of a module with a script")
	}

	missing := &Host{DB: database, Timeout: 5 * time.Second, Settings: map[string]map[string]string{"probe": {"scripts": "nope.js"}}}
	if err := missing.Load(context.Background(), probeDir); err == nil || !strings.Contains(err.Error(), "nope.js") {
		t.Errorf("a script missing from the assets loaded: %v", err)
	}
}
