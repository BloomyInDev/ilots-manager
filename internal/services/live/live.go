// Package live tells the room pages open in browsers that their room changed.
package live

import (
	"encoding/json"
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

// Message is what a module sent its box; Data is any JSON.
type Message struct {
	Module string          `json:"module"`
	Data   json.RawMessage `json:"data"`
}

// maxMessages is how many messages wait for a slow page before a module's are given up.
const maxMessages = 256

// Sub is one open page. C receives after each change to its room. Changes coalesce: a slow reader
// gets one signal for several.
type Sub struct {
	C   <-chan struct{}
	ch  chan struct{}
	hub *Hub
	// tiles are the modules whose box is out of date, and messages those sent, since the last Take.
	tiles    map[string]struct{}
	messages []Message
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

// Send queues a message for the module's box. A page too slow to read them loses that module's, and
// is told its box is out of date instead.
func (h *Hub) Send(roomID string, msg Message) {
	h.each(roomID, func(s *Sub) {
		if len(s.messages) >= maxMessages {
			s.messages = slices.DeleteFunc(s.messages, func(m Message) bool { return m.Module == msg.Module })
			s.tiles[msg.Module] = struct{}{}
			if len(s.messages) >= maxMessages {
				return
			}
		}
		s.messages = append(s.messages, msg)
	})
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

// Take returns what came since the last call: the modules whose box is out of date, sorted, then the
// messages, in order.
func (s *Sub) Take() ([]string, []Message) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	tiles, messages := slices.Sorted(maps.Keys(s.tiles)), s.messages
	clear(s.tiles)
	s.messages = nil
	return tiles, messages
}

// Done closes on Close, so streams end and the HTTP server can shut down.
func (h *Hub) Done() <-chan struct{} { return h.done }

func (h *Hub) Close() { h.once.Do(func() { close(h.done) }) }
