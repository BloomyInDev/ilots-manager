package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"

	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/feed"
	"github.com/bloomyindev/ilots-manager/internal/services/tracker"
	"github.com/bloomyindev/ilots-manager/internal/services/webclient"
	"github.com/bloomyindev/ilots-manager/internal/templates"
)

// clientRetry is how long the client waits before joining again after the room refused it.
const clientRetry = 5 * time.Second

// clientSlot loads the room and the player slot of a client URL, writing the 404 itself.
func (h *Handlers) clientSlot(w http.ResponseWriter, r *http.Request) (models.Room, models.Slot, bool) {
	room, slots, ok := h.loadRoom(w, r)
	if !ok {
		return room, models.Slot{}, false
	}
	slot, found := playerSlot(r, slots)
	if !h.Auth.CanEnter(r, room) || !found {
		http.NotFound(w, r)
		return room, models.Slot{}, false
	}
	return room, slot, true
}

func playerSlot(r *http.Request, slots []models.Slot) (models.Slot, bool) {
	n, err := strconv.Atoi(chi.URLParam(r, "slot"))
	if err != nil {
		return models.Slot{}, false
	}
	for _, s := range slots {
		if s.Slot == n && s.Type == "player" {
			return s, true
		}
	}
	return models.Slot{}, false
}

func (h *Handlers) clientPage(w http.ResponseWriter, r *http.Request) {
	room, slots, ok := h.enterRoom(w, r)
	if !ok {
		return
	}
	slot, ok := playerSlot(r, slots)
	if !ok {
		http.NotFound(w, r)
		return
	}
	render(w, r, http.StatusOK, templates.ClientPage(room, slot))
}

// clientStream joins the room as the slot's text client for as long as the browser listens:
// "status" events say whether it is in, "lines" carry what the room prints, "hints" the helper.
func (h *Handlers) clientStream(w http.ResponseWriter, r *http.Request) {
	room, slot, ok := h.clientSlot(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	catalog, err := h.Tracker.Catalog(ctx, room.ID, slot.Slot)
	if err != nil {
		fail(w, r, err)
		return
	}
	names, err := h.Tracker.Names(ctx, room.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	changes, cancel := h.Live.Subscribe(room.ID)
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	s := &clientStream{w: w, rc: http.NewResponseController(w), ctx: ctx}

	var retry <-chan time.Time
	for {
		// The password may have changed since the stream opened.
		if room, _, err = h.Rooms.Room(room.ID); err != nil || !h.Auth.CanEnter(r, room) {
			return
		}
		if !h.Rooms.Ready(room.ID) {
			connect, err := h.connectView(r, room)
			if err != nil {
				return
			}
			s.send("status", templates.ClientOffline(connect), "")
		} else if port, running := h.Rooms.Port(room.ID); running {
			sess, err := h.Client.Open(ctx, webclient.Target{RoomID: room.ID, Port: port, Password: room.Password,
				Slot: slot.Slot, SlotName: slot.Name})
			if err != nil {
				slog.Info("web client could not join", "room", room.ID, "slot", slot.Slot, "err", err)
			} else {
				s.send("status", templ.NopComponent, sess.ID)
				h.followClient(s, sess, room.ID, slot.Slot, catalog, names)
				sess.Close()
			}
			// A room that sleeps notifies changes first; one that stays up is joined again after a pause.
			s.send("status", templates.ClientLost(), "")
			retry = time.After(clientRetry)
		}
		if s.err != nil || !h.waitClient(s, changes.C, retry, room.ID) {
			return
		}
		retry = nil
	}
}

// waitClient waits for the room to change. After a failed join it waits for the retry pause instead,
// which only the room going to sleep cuts short: every event in the room is a change.
func (h *Handlers) waitClient(s *clientStream, changes <-chan struct{}, retry <-chan time.Time, roomID string) bool {
	ping := time.NewTicker(livePing)
	defer ping.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return false
		case <-h.Live.Done():
			return false
		case <-retry:
			return true
		case <-changes:
			if retry == nil || !h.Rooms.Ready(roomID) {
				return true
			}
		case <-ping.C:
			if s.comment(); s.err != nil {
				return false
			}
		}
	}
}

// followClient relays the session until it ends or the browser leaves.
func (h *Handlers) followClient(s *clientStream, sess *webclient.Session, roomID string, slot int,
	catalog tracker.Catalog, names tracker.Names) {
	var seq int64
	ping := time.NewTicker(livePing)
	defer ping.Stop()
	for s.err == nil {
		msgs, st := sess.Take()
		if len(msgs) > 0 {
			lines := make([]feed.Line, 0, len(msgs))
			for _, m := range msgs {
				seq++
				line, err := h.Feed.Describe(s.ctx, models.Event{ID: seq, RoomID: roomID, Time: m.Time, Type: m.Type,
					Payload: m.Payload})
				if err != nil {
					s.err = err
					return
				}
				lines = append(lines, line)
			}
			s.send("lines", templates.FeedLines(lines), "")
		}
		if st != nil {
			s.send("hints", templates.ClientHints(webclient.View(catalog, *st, names, slot)), "")
		}
		select {
		case <-s.ctx.Done():
			return
		case <-h.Live.Done():
			s.err = context.Canceled
			return
		case <-sess.Done():
			return
		case <-sess.Changed():
		case <-ping.C:
			s.comment()
		}
	}
}

// clientStream writes server-sent events; the first error sticks and ends the stream.
type clientStream struct {
	w   http.ResponseWriter
	rc  *http.ResponseController
	ctx context.Context
	err error
}

func (s *clientStream) send(event string, c templ.Component, session string) {
	if s.err != nil {
		return
	}
	var html bytes.Buffer
	if s.err = c.Render(s.ctx, &html); s.err != nil {
		return
	}
	data := map[string]string{"html": html.String()}
	if event == "status" {
		data["session"] = session
	}
	payload, _ := json.Marshal(data)
	if _, s.err = fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, payload); s.err == nil {
		s.err = s.rc.Flush()
	}
}

func (s *clientStream) comment() {
	if s.err != nil {
		return
	}
	if _, s.err = fmt.Fprint(s.w, ": ping\n\n"); s.err == nil {
		s.err = s.rc.Flush()
	}
}

// clientSay sends a line typed in the client, through the session its stream opened. The session's ID
// is proof enough: whoever is in stays in when the password changes.
func (h *Handlers) clientSay(w http.ResponseWriter, r *http.Request) {
	room, slots, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	slot, ok := playerSlot(r, slots)
	if !ok {
		http.NotFound(w, r)
		return
	}
	sess, ok := h.Client.Get(r.PostFormValue("session"), room.ID, slot.Slot)
	if !ok {
		http.Error(w, "not connected to the room", http.StatusConflict)
		return
	}
	err := sess.Say(r.Context(), r.PostFormValue("text"))
	switch {
	case errors.Is(err, webclient.ErrBadText):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		slog.Warn("web client say", "room", room.ID, "slot", slot.Slot, "err", err)
		http.Error(w, "the room did not take it", http.StatusBadGateway)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
