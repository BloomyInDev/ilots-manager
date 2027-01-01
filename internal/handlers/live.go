package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/live"
	"github.com/bloomyindev/ilots-manager/internal/templates"
)

// livePing keeps proxies from closing an idle stream.
const livePing = 30 * time.Second

// roomLive streams the room page's changes: "feed" events carry new lines, "status" events who is
// online, "tiles" events the modules whose box to load again and "module"
// events what a module sent its box. It never wakes the room.
func (h *Handlers) roomLive(w http.ResponseWriter, r *http.Request) {
	room, _, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	if !h.Auth.CanEnter(r, room) {
		http.NotFound(w, r)
		return
	}
	// EventSource sends Last-Event-ID when it reconnects; ?after= is the page's newest line.
	last, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	if err != nil {
		last, _ = strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	}

	// Subscribe before the first send, so nothing that happens in between is missed.
	sub, cancel := h.Live.Subscribe(room.ID)
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	ping := time.NewTicker(livePing)
	defer ping.Stop()

	var lastStatus []byte
	for {
		if err := h.sendLive(w, r, room, &last, &lastStatus); err != nil {
			return
		}
		if err := sendModules(w, sub); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-h.Live.Done():
			return
		case <-sub.C:
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		}
	}
}

func sendModules(w io.Writer, sub *live.Sub) error {
	tiles, messages := sub.Take()
	if len(tiles) > 0 {
		data, _ := json.Marshal(tiles)
		if _, err := fmt.Fprintf(w, "event: tiles\ndata: %s\n\n", data); err != nil {
			return err
		}
	}
	for _, m := range messages {
		data, _ := json.Marshal(m)
		if _, err := fmt.Fprintf(w, "event: module\ndata: %s\n\n", data); err != nil {
			return err
		}
	}
	return nil
}

// sendLive writes the lines after *last and the status when it differs from *lastStatus.
func (h *Handlers) sendLive(w http.ResponseWriter, r *http.Request, room models.Room, last *int64, lastStatus *[]byte) error {
	lines, err := h.Feed.Lines(r.Context(), room.ID, *last, feedSize)
	if err != nil {
		return err
	}
	if len(lines) > 0 {
		var html bytes.Buffer
		if err := templates.FeedLines(lines).Render(r.Context(), &html); err != nil {
			return err
		}
		*last = lines[len(lines)-1].ID
		data, _ := json.Marshal(map[string]string{"html": html.String()})
		if _, err := fmt.Fprintf(w, "event: feed\nid: %d\ndata: %s\n\n", *last, data); err != nil {
			return err
		}
	}
	// Read again: room is as it was when the stream opened.
	room, err = h.Rooms.DB.Room(room.ID)
	if err != nil {
		return err
	}
	connect, err := h.connectView(r, room)
	if err != nil {
		return err
	}
	var html bytes.Buffer
	if err := templates.Connect(connect).Render(r.Context(), &html); err != nil {
		return err
	}
	players, err := h.Rooms.PlayerStates(room.ID)
	if err != nil {
		return err
	}
	status, _ := json.Marshal(map[string]any{
		"state":   connect.State,
		"connect": html.String(),
		"players": players,
		"ended":   room.Ended,
	})
	if bytes.Equal(status, *lastStatus) {
		return nil
	}
	*lastStatus = status
	_, err = fmt.Fprintf(w, "event: status\ndata: %s\n\n", status)
	return err
}
