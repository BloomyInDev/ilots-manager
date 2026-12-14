package modules

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	extism "github.com/extism/go-sdk"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

const (
	// replaySlice is how long one call takes events from a replay before the host ends it and starts
	// another. Under bounce_timeout, since the bounces a module transforms wait for its calls.
	replaySlice = 100 * time.Millisecond
	// logPage is how many events a replay reads from the DB at a time.
	logPage = 500
)

type eventsInput struct {
	Room   Room `json:"room"`
	Replay bool `json:"replay"`
}

// stream is what next_event hands out during one on_events call; false ends it.
type stream func() (event, bool)

func one(e event) stream {
	taken := false
	return func() (event, bool) {
		first := !taken
		taken = true
		return e, first
	}
}

func (m *Module) onEvents(ctx context.Context, room Room, replay bool, next stream) ([]byte, error) {
	return m.run(ctx, scope{module: m.ID, room: room.ID, quiet: replay, next: next}, "on_events",
		eventsInput{Room: room, Replay: replay})
}

func nextEvent() extism.HostFunction {
	return extism.NewHostFunctionWithStack("next_event",
		func(ctx context.Context, p *extism.CurrentPlugin, stack []uint64) {
			sc, _ := ctx.Value(scopeKey{}).(scope)
			stack[0] = 0
			if sc.next == nil {
				return
			}
			e, ok := sc.next()
			if !ok {
				return
			}
			data, err := json.Marshal(e)
			if err == nil {
				stack[0], err = p.WriteBytes(data)
			}
			if err != nil {
				// Returning 0 would pass for the end of the stream, and lose the rest of it.
				slog.Error("module next_event", "module", sc.module, "room", sc.room, "event", e.ID, "err", err)
				panic(err)
			}
		}, nil, []extism.ValueType{extism.ValueTypePTR})
}

// logReader goes through the events of a room's log that have one of types, oldest first.
type logReader struct {
	db    *db.DB
	room  string
	types []string

	page []models.Event
	// last is the ID of the last event read or skipped.
	last int64
	err  error
}

// more is whether next has an event; it reads the log up to it.
func (l *logReader) more() bool {
	for l.err == nil {
		for len(l.page) > 0 {
			if slices.Contains(l.types, l.page[0].Type) {
				return true
			}
			l.next()
		}
		if l.page, l.err = l.db.EventsFrom(l.room, l.last, logPage); len(l.page) == 0 {
			break
		}
	}
	return false
}

func (l *logReader) next() models.Event {
	ev := l.page[0]
	l.page, l.last = l.page[1:], ev.ID
	return ev
}

// replay streams the room's log to m and returns the ID of the last event it read.
func (h *Host) replay(ctx context.Context, m *Module, room models.Room) (int64, error) {
	info := h.roomInfo(room).For(m.ID)
	log := &logReader{db: h.DB, room: room.ID, types: m.Events}
	for log.more() {
		taken := 0
		var started time.Time
		_, err := m.onEvents(ctx, info, true, func() (event, bool) {
			// The first event is not timed: the module loads its state on it, and a big one would use
			// up the slice, leaving one event per call.
			if taken == 1 {
				started = time.Now()
			}
			if taken > 1 && time.Since(started) > replaySlice || !log.more() {
				return event{}, false
			}
			taken++
			return h.event(ctx, log.next()), true
		})
		if err != nil {
			return 0, err
		}
		if taken == 0 {
			return 0, errors.New("on_events never called next_event")
		}
	}
	return log.last, log.err
}
