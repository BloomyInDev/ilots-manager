package handlers

import (
	"net/http"

	"github.com/bloomyindev/ilots-manager/internal/templates"
)

func (h *Handlers) adminSettings(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, templates.AdminSettings(templates.SettingsSections(h.Config.Settings)))
}

func (h *Handlers) adminEntrypoints(w http.ResponseWriter, r *http.Request) {
	rooms, err := h.Rooms.DB.Rooms()
	if err != nil {
		fail(w, r, err)
		return
	}
	ids := make([]string, len(rooms))
	names := make(map[string]string, len(rooms))
	for i, room := range rooms {
		ids[i], names[room.ID] = room.ID, room.Name
	}
	usage, err := h.Rooms.Entrypoints.Usage(ids)
	if err != nil {
		fail(w, r, err)
		return
	}
	render(w, r, http.StatusOK, templates.AdminEntrypoints(usage, names))
}

func (h *Handlers) adminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.Rooms.DB.Users()
	if err != nil {
		fail(w, r, err)
		return
	}
	rooms, err := h.Rooms.DB.Rooms()
	if err != nil {
		fail(w, r, err)
		return
	}
	owned := map[int64]int{}
	for _, room := range rooms {
		if room.OwnerID != nil {
			owned[*room.OwnerID]++
		}
	}
	rows := make([]templates.UserRow, len(users))
	for i, u := range users {
		rows[i] = templates.UserRow{User: u, Rooms: owned[u.ID]}
	}
	render(w, r, http.StatusOK, templates.AdminUsers(rows, h.Config.Auth.OIDC.AdminGroup))
}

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
