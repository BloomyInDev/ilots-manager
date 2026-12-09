// Package entrypoints hands rooms their public addresses and finds the room behind one.
package entrypoints

import (
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
)

const roomPlaceholder = "{room}"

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

// Acquire gives the room an address in every pool that has one free.
func (s *Service) Acquire(roomID string) error {
	for _, e := range s.List {
		if !e.Pool() {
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

// Addresses are what players type in their client, in configuration order.
func (s *Service) Addresses(roomID string) ([]string, error) {
	leases, err := s.DB.ActiveLeases(roomID)
	if err != nil {
		return nil, err
	}
	held := map[string]string{}
	for _, l := range leases {
		held[l.Entrypoint] = l.Slot
	}
	var out []string
	for _, e := range s.List {
		if !e.Pool() {
			host := strings.Replace(e.Host, roomPlaceholder, roomID, 1)
			out = append(out, shown(e, net.JoinHostPort(host, strconv.Itoa(e.PublicPort))))
			continue
		}
		if slot, ok := held[e.Name]; ok {
			if addr, ok := address(e, slot); ok {
				out = append(out, shown(e, addr))
			}
		}
	}
	return out, nil
}

func shown(e config.Entrypoint, addr string) string {
	if e.TLS {
		return "wss://" + addr
	}
	return addr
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
