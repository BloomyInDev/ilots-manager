package entrypoints

import (
	"time"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

// Usage is one entry point as /admin/entrypoints shows it.
type Usage struct {
	Entrypoint config.Entrypoint
	// Rooms counts the rooms taking players from it.
	Rooms int
	// Held lists, in configuration order, the pool's slots a room holds or held last.
	Held []Held
	// Free counts the pool's slots no awake room holds.
	Free int
}

type Held struct {
	Slot    string
	Address string
	RoomID  string
	// Active: the room holds it now. Otherwise the slot is free and goes back to RoomID first.
	Active   bool
	LastUsed time.Time
}

func (s *Service) Usage(roomIDs []string) ([]Usage, error) {
	out := make([]Usage, len(s.List))
	for i, e := range s.List {
		out[i].Entrypoint = e
	}
	for _, id := range roomIDs {
		on, err := s.Enabled(id)
		if err != nil {
			return nil, err
		}
		for i, e := range s.List {
			if on[e.Name] {
				out[i].Rooms++
			}
		}
	}
	for i, e := range s.List {
		if !e.Pool() {
			continue
		}
		leases, err := s.DB.Leases(e.Name)
		if err != nil {
			return nil, err
		}
		bySlot := make(map[string]int, len(leases))
		for j, l := range leases {
			bySlot[l.Slot] = j
		}
		slots := e.Slots()
		out[i].Free = len(slots)
		for _, slot := range slots {
			j, ok := bySlot[slot]
			if !ok {
				continue
			}
			l := leases[j]
			addr, _ := address(e, slot)
			out[i].Held = append(out[i].Held, Held{Slot: slot, Address: shown(e, addr).Value, RoomID: l.RoomID,
				Active: l.Active, LastUsed: time.Unix(l.LastUsed, 0)})
			if l.Active {
				out[i].Free--
			}
		}
	}
	return out, nil
}
