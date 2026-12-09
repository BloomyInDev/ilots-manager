// Package entrypoints hands rooms their public addresses and finds the room behind one.
package entrypoints

import (
	"errors"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
)

const roomPlaceholder = "{room}"

var ErrNoSuchEntrypoint = errors.New("no such entry point")

type Service struct {
	DB   *db.DB
	List []config.Entrypoint
}

// Prune runs at startup, before any room: leases of removed entry points or slots go, and wake
// pools start empty since no room is running.
func (s *Service) Prune() error {
	var names, wake []string
	for _, e := range s.List {
		names = append(names, e.Name)
		if !e.Pool() {
			continue
		}
		if err := s.DB.PruneLeases(e.Name, e.Slots()); err != nil {
			return err
		}
		if e.Lease == config.LeaseWake {
			wake = append(wake, e.Name)
		}
	}
	if err := s.DB.PruneEntrypoints(names); err != nil {
		return err
	}
	return s.DB.ReleaseAll(wake)
}

// Defaults are the entry points a new room starts with. A lone entry point is always on, or
// rooms would have no address and no way to pick one.
func (s *Service) Defaults() map[string]bool {
	out := make(map[string]bool, len(s.List))
	for _, e := range s.List {
		out[e.Name] = e.Default || len(s.List) == 1
	}
	return out
}

// Enabled is the room's choices over the defaults, for every configured entry point.
func (s *Service) Enabled(roomID string) (map[string]bool, error) {
	chosen, err := s.DB.RoomEntrypoints(roomID)
	if err != nil {
		return nil, err
	}
	out := s.Defaults()
	for name, on := range chosen {
		if _, ok := out[name]; ok && len(s.List) > 1 {
			out[name] = on
		}
	}
	return out, nil
}

// Allows reports whether the room takes players from this entry point.
func (s *Service) Allows(entrypoint, roomID string) (bool, error) {
	on, err := s.Enabled(roomID)
	return on[entrypoint], err
}

// Choose records a new room's entry points; names not configured are ignored.
func (s *Service) Choose(roomID string, chosen map[string]bool) error {
	for _, e := range s.List {
		if err := s.DB.SetRoomEntrypoint(roomID, e.Name, chosen[e.Name]); err != nil {
			return err
		}
	}
	return nil
}

// Set turns one entry point on or off for a room. Turning a pool off drops the room's address in
// it, permanent or not; turning it on while the room runs leases one right away.
func (s *Service) Set(roomID, name string, enabled, running bool) error {
	i := slices.IndexFunc(s.List, func(e config.Entrypoint) bool { return e.Name == name })
	if i < 0 {
		return ErrNoSuchEntrypoint
	}
	e := s.List[i]
	if err := s.DB.SetRoomEntrypoint(roomID, name, enabled); err != nil {
		return err
	}
	switch {
	case !e.Pool():
		return nil
	case !enabled:
		return s.DB.DropLeases(roomID, name)
	case running:
		_, _, err := s.DB.AcquireLease(name, e.Slots(), roomID)
		return err
	}
	return nil
}

// Acquire gives the room an address in every pool it uses that has one free.
func (s *Service) Acquire(roomID string) error {
	on, err := s.Enabled(roomID)
	if err != nil {
		return err
	}
	for _, e := range s.List {
		if !e.Pool() || !on[e.Name] {
			continue
		}
		_, ok, err := s.DB.AcquireLease(e.Name, e.Slots(), roomID)
		if err != nil {
			return err
		}
		if !ok {
			slog.Warn("entry point full, room gets no address in it", "entrypoint", e.Name, "room", roomID)
		}
	}
	return nil
}

// Release hands back the room's addresses in wake pools; permanent ones stay its own.
func (s *Service) Release(roomID string) error {
	var wake []string
	for _, e := range s.List {
		if e.Pool() && e.Lease == config.LeaseWake {
			wake = append(wake, e.Name)
		}
	}
	return s.DB.ReleaseLeases(roomID, wake)
}

// Address is one place players connect to, named by its entry point's label.
type Address struct {
	Label     string
	Value     string
	Encrypted bool
}

// Addresses are what players type in their client, in configuration order.
func (s *Service) Addresses(roomID string) ([]Address, error) {
	reach, err := s.Reach(roomID)
	var out []Address
	for _, r := range reach {
		if r.Address.Value != "" {
			out = append(out, r.Address)
		}
	}
	return out, err
}

// Reach is one entry point the room takes players from; Address is zero when a pool gave it none.
type Reach struct {
	Entrypoint config.Entrypoint
	Address    Address
}

// Reach lists the room's entry points in configuration order.
func (s *Service) Reach(roomID string) ([]Reach, error) {
	leases, err := s.DB.ActiveLeases(roomID)
	if err != nil {
		return nil, err
	}
	held := map[string]string{}
	for _, l := range leases {
		held[l.Entrypoint] = l.Slot
	}
	on, err := s.Enabled(roomID)
	if err != nil {
		return nil, err
	}
	var out []Reach
	for _, e := range s.List {
		if !on[e.Name] {
			continue
		}
		r := Reach{Entrypoint: e}
		if !e.Pool() {
			host := strings.Replace(e.Host, roomPlaceholder, roomID, 1)
			r.Address = shown(e, net.JoinHostPort(host, strconv.Itoa(e.PublicPort)))
		} else if slot, ok := held[e.Name]; ok {
			if addr, ok := address(e, slot); ok {
				r.Address = shown(e, addr)
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func shown(e config.Entrypoint, addr string) Address {
	if e.TLS {
		addr = "wss://" + addr
	}
	return Address{Label: e.Label, Value: addr, Encrypted: e.TLS}
}

func address(e config.Entrypoint, slot string) (string, bool) {
	if e.Type == config.IPPool {
		return net.JoinHostPort(slot, strconv.Itoa(e.Port)), true
	}
	for i, p := range e.Ports {
		if strconv.Itoa(p) != slot {
			continue
		}
		if len(e.PublicPorts) > 0 {
			p = e.PublicPorts[i]
		}
		return net.JoinHostPort(e.PublicHost, strconv.Itoa(p)), true
	}
	return "", false
}

// RoomForHost reads the room id out of a Host header matching the domain's pattern.
func RoomForHost(e config.Entrypoint, host string) (string, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	prefix, suffix, _ := strings.Cut(strings.ToLower(e.Host), roomPlaceholder)
	if !strings.HasPrefix(host, prefix) || !strings.HasSuffix(host, suffix) || len(host) <= len(prefix)+len(suffix) {
		return "", false
	}
	id := host[len(prefix) : len(host)-len(suffix)]
	if strings.ContainsAny(id, ".:") {
		return "", false
	}
	return id, true
}

// RoomForSlot is the room holding the slot, or the one that held it last while nobody else has.
func (s *Service) RoomForSlot(entrypoint, slot string) (string, bool, error) {
	l, err := s.DB.Lease(entrypoint, slot)
	if errors.Is(err, db.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return l.RoomID, true, nil
}
