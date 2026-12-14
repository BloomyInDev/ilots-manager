// Package live tells the room pages open in browsers that their room changed.
package live

import (
	"maps"
	"slices"
	"sync"
)

type Hub struct {
	mu   sync.Mutex
	subs map[string]map[*Sub]struct{}
	done chan struct{}
	once sync.Once
}

func New() *Hub {
	return &Hub{subs: map[string]map[*Sub]struct{}{}, done: make(chan struct{})}
}

// Sub is one open page. C receives after each change to its room. Changes coalesce: a slow reader
// gets one signal for several.
type Sub struct {
	C   <-chan struct{}
	ch  chan struct{}
	hub *Hub
	// tiles are the modules whose box changed since the last Tiles.
	tiles map[string]struct{}
}

func (h *Hub) Subscribe(roomID string) (*Sub, func()) {
	ch := make(chan struct{}, 1)
	s := &Sub{C: ch, ch: ch, hub: h, tiles: map[string]struct{}{}}
	h.mu.Lock()
	if h.subs[roomID] == nil {
		h.subs[roomID] = map[*Sub]struct{}{}
	}
	h.subs[roomID][s] = struct{}{}
	h.mu.Unlock()
	return s, func() {
		h.mu.Lock()
		delete(h.subs[roomID], s)
		if len(h.subs[roomID]) == 0 {
			delete(h.subs, roomID)
		}
		h.mu.Unlock()
	}
}

func (h *Hub) Notify(roomID string) { h.each(roomID, func(*Sub) {}) }

// TileChanged says a module's box on the room page is out of date.
func (h *Hub) TileChanged(roomID, module string) {
	h.each(roomID, func(s *Sub) { s.tiles[module] = struct{}{} })
}

func (h *Hub) each(roomID string, update func(*Sub)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[roomID] {
		update(s)
		select {
		case s.ch <- struct{}{}:
		default:
		}
	}
}

// Tiles returns the modules whose box changed since the last call, sorted.
func (s *Sub) Tiles() []string {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	out := slices.Sorted(maps.Keys(s.tiles))
	clear(s.tiles)
	return out
}

// Done closes on Close, so streams end and the HTTP server can shut down.
func (h *Hub) Done() <-chan struct{} { return h.done }

func (h *Hub) Close() { h.once.Do(func() { close(h.done) }) }
