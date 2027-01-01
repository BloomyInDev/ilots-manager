// Package proxy listens on every entry point and relays game websockets to the room's private port.
package proxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
)

type Rooms interface {
	Room(id string) (models.Room, []models.Slot, error)
	Wake(ctx context.Context, room models.Room) (int, error)
	WakeAsync(room models.Room)
	Ready(id string) bool
}

type Proxy struct {
	Rooms       Rooms
	Entrypoints *entrypoints.Service
	// PublicURL is where a browser opening a game address is sent: the room's page.
	PublicURL   string
	WakeTimeout time.Duration
	// Bounces, when set, reshapes the players' Bounce packets.
	Bounces Bounces
	// Commands, when set, answers the chat commands of the room's modules instead of MultiServer.
	Commands Commands
	// Record gets each DeathLink a player sends, before any reshaping, as the event log's "DeathLink".
	Record func(roomID, typ string, payload []byte)
	// Changed, when set, runs after a room's Clients changed.
	Changed func(roomID string)

	servers []*http.Server
	wg      sync.WaitGroup

	mu      sync.Mutex
	clients map[string]int
}

// Clients counts the game connections being relayed to the room. Unlike the observer's presence, it
// misses nobody after the observer reconnects.
func (p *Proxy) Clients(roomID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.clients[roomID]
}

func (p *Proxy) countClient(roomID string, delta int) {
	p.mu.Lock()
	if p.clients == nil {
		p.clients = map[string]int{}
	}
	p.clients[roomID] += delta
	if p.clients[roomID] == 0 {
		delete(p.clients, roomID)
	}
	p.mu.Unlock()
	if p.Changed != nil {
		p.Changed(roomID)
	}
}

// Start binds every listener before serving any, so a taken port fails startup as a whole.
func (p *Proxy) Start() error {
	type bound struct {
		l net.Listener
		h http.Handler
	}
	var all []bound
	for _, e := range p.Entrypoints.List {
		for addr, h := range p.handlers(e) {
			l, err := net.Listen("tcp", addr)
			if err != nil {
				for _, b := range all {
					_ = b.l.Close()
				}
				return fmt.Errorf("entry point %s: %w", e.Name, err)
			}
			all = append(all, bound{l, h})
		}
	}
	for _, b := range all {
		srv := &http.Server{Handler: b.h, ReadHeaderTimeout: 10 * time.Second}
		p.servers = append(p.servers, srv)
		p.wg.Go(func() {
			if err := srv.Serve(b.l); !errors.Is(err, http.ErrServerClosed) {
				slog.Error("entry point stopped", "addr", b.l.Addr(), "err", err)
			}
		})
	}
	slog.Info("entry points listening", "listeners", len(all))
	return nil
}

// Close stops accepting. Relayed websockets are hijacked, so they end when their room stops.
func (p *Proxy) Close(ctx context.Context) {
	for _, srv := range p.servers {
		_ = srv.Shutdown(ctx)
	}
	p.wg.Wait()
}

// handlers maps each listen address of the entry point to what serves it.
func (p *Proxy) handlers(e config.Entrypoint) map[string]http.Handler {
	out := map[string]http.Handler{}
	switch e.Type {
	case config.Domain:
		out[e.Listen] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := entrypoints.RoomForHost(e, r.Host)
			p.serve(w, r, id, ok && p.allows(e.Name, id), nil, true)
		})
	case config.PortPool:
		for _, port := range e.Ports {
			slot := strconv.Itoa(port)
			out[net.JoinHostPort(e.ListenIP, slot)] = p.slotHandler(e.Name, slot)
		}
	case config.IPPool:
		for _, ip := range e.IPs {
			out[net.JoinHostPort(ip.String(), strconv.Itoa(e.Port))] = p.slotHandler(e.Name, ip.String())
		}
	}
	return out
}

func (p *Proxy) slotHandler(entrypoint, slot string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok, err := p.Entrypoints.RoomForSlot(entrypoint, slot)
		if err != nil {
			slog.Error("look up lease", "entrypoint", entrypoint, "slot", slot, "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		// Waking hands the slot back to its last room, unless another room took it in between.
		stillHeld := func() bool {
			again, ok, err := p.Entrypoints.RoomForSlot(entrypoint, slot)
			return err == nil && ok && again == id
		}
		p.serve(w, r, id, ok && p.allows(entrypoint, id), stillHeld, false)
	})
}

// allows is false for a room that turned this entry point off: it isn't reachable there.
func (p *Proxy) allows(entrypoint, roomID string) bool {
	on, err := p.Entrypoints.Allows(entrypoint, roomID)
	if err != nil {
		slog.Error("room entry points", "room", roomID, "err", err)
	}
	return on
}

// serve relays a game client to the room. With turnAway, a client reaching a room that isn't ready
// is told it is starting and disconnected, rather than held until the room accepts connections.
func (p *Proxy) serve(w http.ResponseWriter, r *http.Request, id string, ok bool, stillHeld func() bool, turnAway bool) {
	if !ok {
		http.Error(w, "no room at this address", http.StatusNotFound)
		return
	}
	room, _, err := p.Rooms.Room(id)
	if errors.Is(err, db.ErrNotFound) {
		http.Error(w, "no room at this address", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("proxy room", "room", id, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Redirect(w, r, p.PublicURL+"/rooms/"+room.ID, http.StatusFound)
		return
	}

	if turnAway && !p.Rooms.Ready(room.ID) {
		p.Rooms.WakeAsync(room)
		turnAwayStarting(w, r)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), p.WakeTimeout)
	port, err := p.Rooms.Wake(ctx, room)
	cancel()
	if err != nil {
		slog.Error("wake room for a player", "room", room.ID, "err", err)
		http.Error(w, "the room could not start", http.StatusBadGateway)
		return
	}
	if stillHeld != nil && !stillHeld() {
		http.Error(w, "this address now belongs to another room", http.StatusServiceUnavailable)
		return
	}
	p.relay(w, r, room.ID, port)
}

// startingMessage is what Archipelago clients print: they show PrintJSON text but not a close reason.
const startingMessage = `[{"cmd":"PrintJSON","data":[{"text":"The room was asleep and is starting now: connect again in a few seconds."}]}]`

func turnAwayStarting(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(startingMessage)); err != nil {
		return
	}
	// Not 1013: CommonClient shows an error box for any close but a normal one.
	_ = c.Close(websocket.StatusNormalClosure, "room starting")
}
