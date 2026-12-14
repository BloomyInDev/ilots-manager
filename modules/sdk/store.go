package sdk

import "encoding/json"

// flushes write back what a call changed, once its handlers are done; a call that fails keeps nothing.
var flushes []func() error

// Stored is a value kept as JSON in this module's storage in this room.
type Stored[T any] struct {
	key           string
	v             T
	loaded, dirty bool
}

// Store declares a value, empty being what it is before anything is saved. Give its maps there:
// each call starts from a fresh instance, so nothing is shared between two.
func Store[T any](key string, empty T) *Stored[T] {
	s := &Stored[T]{key: key, v: empty}
	flushes = append(flushes, func() error {
		if !s.dirty {
			return nil
		}
		data, err := json.Marshal(s.v)
		if err == nil {
			KVSet(s.key, data)
		}
		return err
	})
	return s
}

func (s *Stored[T]) Load() T {
	s.load()
	return s.v
}

// Update changes the value in place.
func (s *Stored[T]) Update(fn func(*T)) {
	s.load()
	fn(&s.v)
	s.dirty = true
}

func (s *Stored[T]) Save(v T) { s.v, s.loaded, s.dirty = v, true, true }

func (s *Stored[T]) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	if data := KVGet(s.key); data != nil {
		_ = json.Unmarshal(data, &s.v)
	}
}

func flush() error {
	for _, f := range flushes {
		if err := f(); err != nil {
			return err
		}
	}
	return nil
}
