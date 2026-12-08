package handlers

import (
	"net/http"

	"github.com/bloomyindev/ilots-manager/internal/templates"
)

func (h *Handlers) adminModules(w http.ResponseWriter, r *http.Request) {
	rooms, err := h.Rooms.DB.ModuleRooms()
	if err != nil {
		fail(w, r, err)
		return
	}
	var rows []templates.ModuleStats
	for _, m := range h.Modules.Modules() {
		rows = append(rows, templates.ModuleStats{Module: m, Rooms: rooms[m.ID], Stats: m.Stats()})
	}
	render(w, r, http.StatusOK, templates.AdminModules(rows, h.Config.Paths.Modules))
}
