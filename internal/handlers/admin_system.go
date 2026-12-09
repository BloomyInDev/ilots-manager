package handlers

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/bloomyindev/ilots-manager/internal/templates"
)

// buildVersion is the module version, or the commit for a build from a checkout.
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	v := info.Main.Version
	var rev string
	var dirty bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	// Go stamps a checkout build with a pseudo-version, v0.0.0-<time>-<commit>: the commit says more.
	if (v == "" || v == "(devel)" || strings.HasPrefix(v, "v0.0.0-")) && rev != "" {
		v = rev[:min(len(rev), 7)]
		if dirty {
			v += "+dirty"
		}
	}
	return v
}

func dirSize(dir string) (size int64, files int) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			size += info.Size()
			files++
		}
		return nil
	})
	return size, files
}

func fileSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}

func (h *Handlers) adminSystem(w http.ResponseWriter, r *http.Request) {
	rooms, err := h.Rooms.List()
	if err != nil {
		fail(w, r, err)
		return
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	db := h.Config.DBPath()
	roomsSize, _ := dirSize(h.Config.RoomsDir())
	render(w, r, http.StatusOK, templates.AdminSystem(templates.SystemInfo{
		Version:     buildVersion(),
		GoVersion:   runtime.Version(),
		Archipelago: h.archipelagoVersion(),
		Started:     h.Started,
		DataDir:     h.Config.Paths.Data,
		DBSize:      fileSize(db) + fileSize(db+"-wal"),
		RoomsSize:   roomsSize,
		Rooms:       len(rooms),
		Awake:       len(h.Rooms.Runner.Awake()),
		Modules:     len(h.Modules.Modules()),
		Goroutines:  runtime.NumGoroutine(),
		Memory:      mem.Sys,
	}))
}
