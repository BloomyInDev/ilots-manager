// Package observer connects to each awake room as a tracker client and keeps, in memory, who is
// online and who has reached their goal.
package observer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// clientGoal is ClientStatus.CLIENT_GOAL in Archipelago's NetUtils.py.
const clientGoal = 30

type State struct {
	Online bool `json:"online"`
	Goal   bool `json:"goal"`
}

// Room is what the observer needs to join a room: any slot name works for a tracker.
type Room struct {
	ID       string
	Port     int
	Password string
	SlotName string
}

type Observer struct {
	// Alive reports whether the room's server still runs; the observer stops retrying once it doesn't.
	Alive func(roomID string) bool
	Retry time.Duration

	mu      sync.Mutex
	watches map[string]*watch
}

type watch struct {
	cancel context.CancelFunc

	mu sync.Mutex
	// clients counts connections per slot, any client kind, ours excluded. Part packets carry no
	// tags, so "online" means at least one client of any kind is on that slot.
	clients map[int]int
	status  map[int]int
}

func (o *Observer) Watch(room Room) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.watches[room.ID]; ok {
		return
	}
	if o.watches == nil {
		o.watches = map[string]*watch{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &watch{cancel: cancel, clients: map[int]int{}, status: map[int]int{}}
	o.watches[room.ID] = w
	go o.run(ctx, w, room)
}

// States is nil for a room nobody watches, which is every asleep room.
func (o *Observer) States(roomID string) map[int]State {
	o.mu.Lock()
	w, ok := o.watches[roomID]
	o.mu.Unlock()
	if !ok {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	states := map[int]State{}
	for slot, n := range w.clients {
		if n > 0 {
			states[slot] = State{Online: true}
		}
	}
	for slot, st := range w.status {
		if st == clientGoal {
			s := states[slot]
			s.Goal = true
			states[slot] = s
		}
	}
	return states
}

func (o *Observer) Forget(roomID string) {
	o.mu.Lock()
	w, ok := o.watches[roomID]
	delete(o.watches, roomID)
	o.mu.Unlock()
	if ok {
		w.cancel()
	}
}

func (o *Observer) Close() {
	o.mu.Lock()
	ids := make([]string, 0, len(o.watches))
	for id := range o.watches {
		ids = append(ids, id)
	}
	o.mu.Unlock()
	for _, id := range ids {
		o.Forget(id)
	}
}

func (o *Observer) run(ctx context.Context, w *watch, room Room) {
	for {
		err := w.session(ctx, room)
		if ctx.Err() != nil {
			return
		}
		if o.Alive != nil && !o.Alive(room.ID) {
			o.Forget(room.ID)
			return
		}
		// Joins that happen while we're away are lost, so start again from "nobody online".
		slog.Warn("observer lost its room, reconnecting", "room", room.ID, "err", err)
		w.mu.Lock()
		clear(w.clients)
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(o.Retry):
		}
	}
}

type packet struct {
	Cmd    string                     `json:"cmd"`
	Type   string                     `json:"type"`
	Team   int                        `json:"team"`
	Slot   int                        `json:"slot"`
	Tags   []string                   `json:"tags"`
	Errors []string                   `json:"errors"`
	Key    string                     `json:"key"`
	Value  json.RawMessage            `json:"value"`
	Keys   map[string]json.RawMessage `json:"keys"`
	Slots  map[string]json.RawMessage `json:"slot_info"`
}

var errRefused = errors.New("connection refused by the room")

func (w *watch) session(ctx context.Context, room Room) error {
	c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+strconv.Itoa(room.Port), nil)
	if err != nil {
		return err
	}
	defer func() { _ = c.CloseNow() }()
	// Connected lists every slot; a 67-player room is far past the 32 KiB default.
	c.SetReadLimit(64 << 20)

	connect := map[string]any{
		"cmd": "Connect", "name": room.SlotName, "game": "", "password": room.Password,
		"tags": []string{"Tracker"}, "items_handling": 0, "uuid": "ilots-manager", "slot_data": false,
		"version": map[string]any{"major": 0, "minor": 6, "build": 8, "class": "Version"},
	}
	if err := wsjson.Write(ctx, c, []any{connect}); err != nil {
		return err
	}

	team, self, skippedSelf := 0, 0, false
	for {
		var packets []packet
		if err := wsjson.Read(ctx, c, &packets); err != nil {
			return err
		}
		for _, p := range packets {
			switch p.Cmd {
			case "ConnectionRefused":
				return fmt.Errorf("%w: %v", errRefused, p.Errors)
			case "Connected":
				team, self = p.Team, p.Slot
				keys := statusKeys(team, p.Slots)
				for _, cmd := range []string{"Get", "SetNotify"} {
					if err := wsjson.Write(ctx, c, []any{map[string]any{"cmd": cmd, "keys": keys}}); err != nil {
						return err
					}
				}
			case "Retrieved":
				for k, v := range p.Keys {
					w.setStatus(team, k, v)
				}
			case "SetReply":
				w.setStatus(team, p.Key, p.Value)
			case "PrintJSON":
				if p.Team != team || (p.Type != "Join" && p.Type != "Part") {
					continue
				}
				// The server announces our own join too; it isn't a player.
				if p.Type == "Join" && p.Slot == self && !skippedSelf && slices.Contains(p.Tags, "Tracker") {
					skippedSelf = true
					continue
				}
				w.mu.Lock()
				if p.Type == "Join" {
					w.clients[p.Slot]++
				} else if w.clients[p.Slot] > 0 {
					w.clients[p.Slot]--
				}
				w.mu.Unlock()
			}
		}
	}
}

func statusKeys(team int, slots map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(slots))
	for slot := range slots {
		keys = append(keys, fmt.Sprintf("_read_client_status_%d_%s", team, slot))
	}
	return keys
}

func (w *watch) setStatus(team int, key string, value json.RawMessage) {
	rest, ok := strings.CutPrefix(key, fmt.Sprintf("_read_client_status_%d_", team))
	if !ok {
		return
	}
	slot, err := strconv.Atoi(rest)
	if err != nil {
		return
	}
	var status int
	_ = json.Unmarshal(value, &status)
	w.mu.Lock()
	w.status[slot] = status
	w.mu.Unlock()
}
