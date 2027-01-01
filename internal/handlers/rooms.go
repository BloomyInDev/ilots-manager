package handlers

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/apexport"
	"github.com/bloomyindev/ilots-manager/internal/services/auth"
	"github.com/bloomyindev/ilots-manager/internal/services/cards"
	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
	"github.com/bloomyindev/ilots-manager/internal/services/modules"
	"github.com/bloomyindev/ilots-manager/internal/services/rooms"
	"github.com/bloomyindev/ilots-manager/internal/services/tracker"
	"github.com/bloomyindev/ilots-manager/internal/templates"
)

const (
	// feedSize is how many events the room page shows; older ones stay in the DB.
	feedSize = 200
	// consoleTail is how much server output the console shows.
	consoleTail = 64 << 10
)

func (h *Handlers) RoomsRouter() chi.Router {
	r := chi.NewRouter()
	r.With(h.Auth.RequireUser).Post("/", h.createRoom)
	r.With(h.Auth.RequireUser).Get("/new", h.newRoomForm)
	r.Get("/{id}", h.roomPage)
	r.With(h.requireManager).Get("/{id}/manage", h.manageRoom)
	r.With(h.requireManager).Post("/{id}/name", h.renameRoom)
	r.With(h.requireManager).Post("/{id}/password", h.changeRoomPassword)
	r.Post("/{id}/unlock", h.unlockRoom)
	r.Post("/{id}/claim", h.claimSlot)
	r.Post("/{id}/wake", h.wakeRoom)
	r.With(h.Auth.RequireAdmin).Post("/{id}/stop", h.stopRoom)
	r.Get("/{id}/live", h.roomLive)
	r.Get("/{id}/panels/{module}", h.modulePanel)
	r.With(h.requireManager).Get("/{id}/console", h.consoleLog)
	r.With(h.requireManager).Post("/{id}/console", h.consoleCommand)
	r.Get("/{id}/tracker", h.roomTracker)
	r.Get("/{id}/tracker/{slot}", h.playerTracker)
	r.Get("/{id}/client/{slot}", h.clientPage)
	r.Get("/{id}/client/{slot}/stream", h.clientStream)
	r.Post("/{id}/client/{slot}/say", h.clientSay)
	r.Get("/{id}/files/{name}", h.roomFile)
	r.With(h.requireManager).Post("/{id}/modules/{module}", h.toggleModule)
	r.With(h.requireManager).Post("/{id}/cards/{card}", h.arrangeCard)
	r.With(h.requireManager).Post("/{id}/entrypoints/{name}", h.toggleEntrypoint)
	r.Get("/{id}/m/{module}", h.moduleRoute)
	r.Get("/{id}/m/{module}/*", h.moduleRoute)
	r.Post("/{id}/m/{module}/*", h.moduleRoute)
	r.With(h.requireManager).Post("/{id}/delete", h.deleteRoom)
	return r
}

// requireManager lets through the room's owner and admins; to anyone else the room doesn't exist.
func (h *Handlers) requireManager(next http.Handler) http.Handler {
	return h.Auth.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		room, _, ok := h.loadRoom(w, r)
		if !ok {
			return
		}
		if !h.Auth.CanManage(r, room) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// home lists the user's rooms; an admin sees every room, with its owner.
func (h *Handlers) home(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var list []models.Room
	var err error
	if u.Admin {
		list, err = h.Rooms.List()
	} else {
		list, err = h.Rooms.OwnedBy(u.ID)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	owners := map[int64]string{}
	if u.Admin {
		users, err := h.Rooms.DB.Users()
		if err != nil {
			fail(w, r, err)
			return
		}
		for _, o := range users {
			owners[o.ID] = o.Username
		}
	}
	rows := make([]templates.RoomRow, len(list))
	for i, room := range list {
		rows[i] = templates.RoomRow{Room: room, Running: h.Rooms.Running(room.ID)}
		if room.OwnerID != nil {
			rows[i].Owner = owners[*room.OwnerID]
		}
	}
	render(w, r, http.StatusOK, templates.RoomList(rows, u.Admin))
}

func (h *Handlers) newRoomForm(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, templates.NewRoom(h.newRoomView("")))
}

func (h *Handlers) refuseUpload(w http.ResponseWriter, r *http.Request, status int, msg string) {
	render(w, r, status, templates.NewRoom(h.newRoomView(msg)))
}

func (h *Handlers) newRoomView(msg string) templates.NewRoomView {
	return templates.NewRoomView{Error: msg, Entrypoints: h.entrypointChoices(h.Rooms.Entrypoints.Defaults())}
}

func (h *Handlers) entrypointChoices(on map[string]bool) []templates.EntrypointChoice {
	var out []templates.EntrypointChoice
	for _, e := range h.Rooms.Entrypoints.List {
		out = append(out, templates.EntrypointChoice{Name: e.Name, Label: e.Label, On: on[e.Name]})
	}
	return out
}

// chosenEntrypoints reads the form's boxes; nil means the defaults, when there was nothing to choose.
func (h *Handlers) chosenEntrypoints(r *http.Request) (map[string]bool, bool) {
	if len(h.Rooms.Entrypoints.List) < 2 {
		return nil, true
	}
	chosen := map[string]bool{}
	for _, name := range r.Form["entrypoint"] {
		chosen[name] = true
	}
	for _, e := range h.Rooms.Entrypoints.List {
		if chosen[e.Name] {
			return chosen, true
		}
	}
	return nil, false
}

func (h *Handlers) createRoom(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if limit := h.Config.Rooms.MaxPerUser; limit > 0 && !u.Admin {
		owned, err := h.Rooms.OwnedBy(u.ID)
		if err != nil {
			fail(w, r, err)
			return
		}
		if len(owned) >= limit {
			h.refuseUpload(w, r, http.StatusForbidden,
				fmt.Sprintf("You have reached the room limit (%d): delete one first.", limit))
			return
		}
	}
	maxUpload := h.Config.Rooms.MaxUpload
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	file, header, err := r.FormFile("seed")
	if err != nil {
		h.refuseUpload(w, r, http.StatusBadRequest,
			fmt.Sprintf("Pick a generated multiworld to upload (%d MB at most).", maxUpload>>20))
		return
	}
	defer file.Close()

	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		h.refuseUpload(w, r, http.StatusBadRequest, "Give the room a name.")
		return
	}
	chosen, ok := h.chosenEntrypoints(r)
	if !ok {
		h.refuseUpload(w, r, http.StatusBadRequest, "Pick at least one way for players to connect.")
		return
	}
	room, err := h.Rooms.Create(r.Context(), u.ID, name, r.FormValue("password"), filepath.Ext(header.Filename), file,
		chosen)
	var tooNew *rooms.TooNewError
	switch {
	case errors.As(err, &tooNew):
		slog.Info("upload refused", "file", header.Filename, "err", err)
		h.refuseUpload(w, r, http.StatusBadRequest, fmt.Sprintf(
			"This multiworld needs Archipelago %s or newer to host, and this server runs %s.", tooNew.Needs, tooNew.Runs))
		return
	case errors.Is(err, rooms.ErrNotAMultiworld):
		slog.Info("upload refused", "file", header.Filename, "err", err)
		msg := "That file is not a multiworld this server can host."
		if v, verr := h.Rooms.Exporter.Version(r.Context()); verr == nil {
			msg += fmt.Sprintf(" Was it generated by Archipelago %s or older?", apexport.VersionString(v))
		}
		h.refuseUpload(w, r, http.StatusBadRequest, msg)
		return
	case err != nil:
		fail(w, r, err)
		return
	}
	if err := h.Modules.EnableDefaults(r.Context(), room); err != nil {
		slog.Error("enable default modules", "room", room.ID, "err", err)
	}
	http.Redirect(w, r, "/rooms/"+room.ID, http.StatusSeeOther)
}

// loadRoom writes the 404 itself, so callers only handle the found case.
func (h *Handlers) loadRoom(w http.ResponseWriter, r *http.Request) (models.Room, []models.Slot, bool) {
	room, slots, err := h.Rooms.Room(chi.URLParam(r, "id"))
	if errors.Is(err, db.ErrNotFound) {
		http.NotFound(w, r)
		return models.Room{}, nil, false
	}
	if err != nil {
		fail(w, r, err)
		return models.Room{}, nil, false
	}
	return room, slots, true
}

func (h *Handlers) roomPage(w http.ResponseWriter, r *http.Request) {
	room, slots, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	if !h.Auth.CanEnter(r, room) {
		render(w, r, http.StatusOK, templates.RoomLocked(room, false))
		return
	}

	view := templates.RoomView{Room: room, Slots: slots, Manager: h.Auth.CanManage(r, room)}
	var err error
	if view.Connect, err = h.connectView(r, room); err != nil {
		fail(w, r, err)
		return
	}
	if view.States, err = h.Rooms.PlayerStates(room.ID); err != nil {
		fail(w, r, err)
		return
	}

	files, err := h.Rooms.Files(room.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	view.Files = files
	if view.Feed, err = h.Feed.Lines(r.Context(), room.ID, 0, feedSize); err != nil {
		slog.Error("room feed", "room", room.ID, "err", err)
	}
	view.Mine = claimedSlots(r, room, slots)
	list, err := h.Cards.Room(room.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	var hidden []string
	for _, c := range list {
		if !c.Hidden {
			view.Cards = append(view.Cards, c.ID)
		} else if c.Module != nil {
			hidden = append(hidden, c.Module.ID)
		}
	}
	view.Panels = map[string]modules.Panel{}
	for _, p := range h.Modules.Panels(r.Context(), room, h.viewer(r, room, slots), hidden...) {
		view.Panels[cards.ModuleCard(p.Module.ID)] = p
	}
	render(w, r, http.StatusOK, templates.RoomPage(view))
}

func (h *Handlers) connectView(r *http.Request, room models.Room) (templates.ConnectView, error) {
	v := templates.ConnectView{RoomID: room.ID, State: h.Rooms.State(room.ID), Password: room.Password != ""}
	switch v.State {
	case rooms.Running:
		u, ok := auth.UserFrom(r.Context())
		v.CanStop = ok && u.Admin && h.Connected(room.ID) == 0
		var err error
		v.Addresses, err = h.Rooms.Addresses(room.ID)
		return v, err
	case rooms.Asleep:
		v.WakeFailed = h.Rooms.WakeFailed(room.ID)
	}
	return v, nil
}

// wakeRoom starts the room for anyone who may enter it; the page follows the start over /live.
func (h *Handlers) wakeRoom(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	if !h.Auth.CanEnter(r, room) {
		http.NotFound(w, r)
		return
	}
	h.Rooms.WakeAsync(room)
	if r.Header.Get("Accept") == "text/plain" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	http.Redirect(w, r, "/rooms/"+room.ID, http.StatusSeeOther)
}

// stopRoom checks again that the room is empty: a client cut off would reconnect and wake it.
func (h *Handlers) stopRoom(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	if h.Connected(room.ID) > 0 {
		http.Error(w, "someone is connected to this room", http.StatusConflict)
		return
	}
	h.Rooms.Stop(room.ID)
	http.Redirect(w, r, "/rooms/"+room.ID, http.StatusSeeOther)
}

func (h *Handlers) manageRoom(w http.ResponseWriter, r *http.Request) {
	if room, _, ok := h.loadRoom(w, r); ok {
		h.renderManage(w, r, room, http.StatusOK, "")
	}
}

func (h *Handlers) renameRoom(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		h.renderManage(w, r, room, http.StatusBadRequest, "Give the room a name.")
		return
	}
	if err := h.Rooms.Rename(room.ID, name); err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/rooms/"+room.ID+"/manage", http.StatusSeeOther)
}

func (h *Handlers) changeRoomPassword(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	err := h.Rooms.SetPassword(room.ID, r.PostFormValue("password"))
	if errors.Is(err, rooms.ErrBadPassword) {
		h.renderManage(w, r, room, http.StatusBadRequest,
			"Archipelago can't use that password: pick another, or leave it empty for an open room.")
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/rooms/"+room.ID+"/manage", http.StatusSeeOther)
}

func (h *Handlers) renderManage(w http.ResponseWriter, r *http.Request, room models.Room, status int, msg string) {
	log, err := h.Rooms.ServerLog(room.ID, consoleTail)
	if err != nil {
		fail(w, r, err)
		return
	}
	enabled, err := h.Modules.Enabled(room.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	addresses, err := h.Rooms.Addresses(room.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	on, err := h.Rooms.Entrypoints.Enabled(room.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	cardList, err := h.Cards.Room(room.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	view := templates.ManageView{Room: room, Error: msg, Cards: cardList, Running: h.Rooms.Running(room.ID), Spoiler: h.Rooms.SpoilerName(room.ID),
		Log: log, Addresses: addresses, Entrypoints: h.entrypointChoices(on)}
	for _, m := range h.Modules.Modules() {
		view.Modules = append(view.Modules, templates.ModuleRow{Module: m, Enabled: slices.Contains(enabled, m)})
	}
	render(w, r, status, templates.RoomManage(view))
}

func (h *Handlers) toggleModule(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "module")
	var err error
	if r.FormValue("enable") == "true" {
		err = h.Modules.Enable(r.Context(), room, id)
	} else {
		err = h.Modules.Disable(room.ID, id)
	}
	if errors.Is(err, modules.ErrNoSuchModule) {
		http.NotFound(w, r)
		return
	}
	if errors.Is(err, modules.ErrCommandTaken) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/rooms/"+room.ID+"/manage", http.StatusSeeOther)
}

func (h *Handlers) arrangeCard(w http.ResponseWriter, r *http.Request) {
	roomID, card := chi.URLParam(r, "id"), chi.URLParam(r, "card")
	var err error
	switch r.FormValue("action") {
	case "up":
		err = h.Cards.Move(roomID, card, -1)
	case "down":
		err = h.Cards.Move(roomID, card, 1)
	case "hide":
		err = h.Cards.SetHidden(roomID, card, true)
	case "show":
		err = h.Cards.SetHidden(roomID, card, false)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if errors.Is(err, cards.ErrNoSuchCard) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/rooms/"+roomID+"/manage#cards", http.StatusSeeOther)
}

func (h *Handlers) toggleEntrypoint(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	name := chi.URLParam(r, "name")
	enable := r.FormValue("enable") == "true"
	if !enable {
		on, err := h.Rooms.Entrypoints.Enabled(room.ID)
		if err != nil {
			fail(w, r, err)
			return
		}
		others := 0
		for n, v := range on {
			if v && n != name {
				others++
			}
		}
		if others == 0 {
			http.Error(w, "A room needs at least one entry point.", http.StatusConflict)
			return
		}
	}
	err := h.Rooms.SetEntrypoint(room.ID, name, enable)
	if errors.Is(err, entrypoints.ErrNoSuchEntrypoint) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/rooms/"+room.ID+"/manage", http.StatusSeeOther)
}

// moduleRoute hands /rooms/{id}/m/{module}/... to the module, behind the room password.
func (h *Handlers) moduleRoute(w http.ResponseWriter, r *http.Request) {
	room, slots, ok := h.enterRoom(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	req := modules.Request{Method: r.Method, Path: "/" + chi.URLParam(r, "*"), Query: r.URL.Query(),
		Form: r.PostForm, Viewer: h.viewer(r, room, slots)}
	m, resp, err := h.Modules.Route(r.Context(), room, chi.URLParam(r, "module"), req)
	if errors.Is(err, modules.ErrNoSuchModule) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	if resp.ContentType != "" {
		w.Header().Set("Content-Type", resp.ContentType)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.Status)
		_, _ = io.WriteString(w, resp.Body)
		return
	}
	render(w, r, resp.Status, templates.ModulePage(room, m, resp.HTML))
}

// moduleAsset is open to anyone: a module's files are code, the same in every room.
func (h *Handlers) moduleAsset(w http.ResponseWriter, r *http.Request) {
	a, ok := h.Modules.Asset(chi.URLParam(r, "module"), chi.URLParam(r, "hash"), chi.URLParam(r, "*"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", a.Type)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Vary", "Accept-Encoding")
	data := a.Data
	if a.Gzip != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		data = a.Gzip
	}
	_, _ = w.Write(data)
}

// modulePanel renders one module's box again, for a room page told it changed.
func (h *Handlers) modulePanel(w http.ResponseWriter, r *http.Request) {
	room, slots, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	if !h.Auth.CanEnter(r, room) {
		http.NotFound(w, r)
		return
	}
	html, err := h.Modules.Panel(r.Context(), room, chi.URLParam(r, "module"), h.viewer(r, room, slots))
	if errors.Is(err, modules.ErrNoSuchModule) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, html)
}

func (h *Handlers) viewer(r *http.Request, room models.Room, slots []models.Slot) modules.Viewer {
	return modules.Viewer{Manager: h.Auth.CanManage(r, room), Slots: claimedSlots(r, room, slots)}
}

func (h *Handlers) consoleLog(w http.ResponseWriter, r *http.Request) {
	log, err := h.Rooms.ServerLog(chi.URLParam(r, "id"), consoleTail)
	if err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, log)
}

func (h *Handlers) consoleCommand(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	// One line: a newline would type a second command.
	line := strings.TrimSpace(strings.SplitN(r.FormValue("command"), "\n", 2)[0])
	if line != "" && !h.Rooms.Console(id, line) {
		http.Error(w, "the room is asleep", http.StatusConflict)
		return
	}
	if r.Header.Get("Accept") == "text/plain" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/rooms/"+id+"/manage", http.StatusSeeOther)
}

// enterRoom loads a room the visitor may see; anyone else is sent to its password form.
func (h *Handlers) enterRoom(w http.ResponseWriter, r *http.Request) (models.Room, []models.Slot, bool) {
	room, slots, ok := h.loadRoom(w, r)
	if !ok {
		return room, nil, false
	}
	if !h.Auth.CanEnter(r, room) {
		http.Redirect(w, r, "/rooms/"+room.ID, http.StatusSeeOther)
		return room, nil, false
	}
	return room, slots, true
}

func (h *Handlers) roomTracker(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.enterRoom(w, r)
	if !ok {
		return
	}
	t, err := h.Tracker.Room(r.Context(), room.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	render(w, r, http.StatusOK, templates.TrackerPage(room, t))
}

func (h *Handlers) playerTracker(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.enterRoom(w, r)
	if !ok {
		return
	}
	slot, err := strconv.Atoi(chi.URLParam(r, "slot"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p, err := h.Tracker.Player(r.Context(), room.ID, slot)
	if errors.Is(err, tracker.ErrNoSuchPlayer) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	render(w, r, http.StatusOK, templates.PlayerTrackerPage(room, p))
}

func (h *Handlers) unlockRoom(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	if !h.Auth.Unlock(w, room, r.PostFormValue("password")) {
		render(w, r, http.StatusUnauthorized, templates.RoomLocked(room, true))
		return
	}
	http.Redirect(w, r, "/rooms/"+room.ID, http.StatusSeeOther)
}

func (h *Handlers) roomFile(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	if !h.Auth.CanEnter(r, room) {
		http.NotFound(w, r)
		return
	}
	name := chi.URLParam(r, "name")
	rc, err := h.Rooms.OpenFile(room.ID, name, h.Auth.CanManage(r, room))
	if errors.Is(err, rooms.ErrNoSuchFile) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	defer rc.Close()

	base := path.Base(name)
	if strings.HasSuffix(base, ".txt") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": base}))
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := io.Copy(w, rc); err != nil {
		slog.Warn("send room file", "room", room.ID, "file", name, "err", err)
	}
}

func (h *Handlers) deleteRoom(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	h.Tracker.Forget(id)
	if err := h.Rooms.Delete(id); err != nil && !errors.Is(err, db.ErrNotFound) {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
