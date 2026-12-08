// Package live tells the room pages open in browsers that their room changed.
package live

import "sync"

type Hub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
	done chan struct{}
	once sync.Once
}

func New() *Hub {
	return &Hub{subs: map[string]map[chan struct{}]struct{}{}, done: make(chan struct{})}
}

// Subscribe returns a channel that receives after each change to the room. Changes coalesce: a
// slow reader gets one signal for several.
func (h *Hub) Subscribe(roomID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.subs[roomID] == nil {
		h.subs[roomID] = map[chan struct{}]struct{}{}
	}
	h.subs[roomID][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[roomID], ch)
		if len(h.subs[roomID]) == 0 {
			delete(h.subs, roomID)
		}
		h.mu.Unlock()
	}
}

func (h *Hub) Notify(roomID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[roomID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Done closes on Close, so streams end and the HTTP server can shut down.
func (h *Hub) Done() <-chan struct{} { return h.done }

func (h *Hub) Close() { h.once.Do(func() { close(h.done) }) }
