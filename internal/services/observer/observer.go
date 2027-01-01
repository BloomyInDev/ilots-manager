// Package observer connects to each awake room as a tracker client. It keeps, in memory, who is
// online and who has reached their goal, and hands every event worth logging to Record.
package observer

import (
	"cmp"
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
	// Record gets each logged event, a PrintJSON under its type. Deathlinks come from the proxy.
	Record func(roomID, typ string, payload []byte)
	// Goal and Released run before the Changed or Record that follows from them. Goal comes from the slot's status, so it also covers one reached while we were away.
	Goal     func(roomID string, slot int)
	Released func(roomID string, slot int)
	// Changed runs after someone's online or goal status may have changed.
	Changed func(roomID string)

	mu      sync.Mutex
	watches map[string]*watch
}

type watch struct {
	cancel   context.CancelFunc
	record   func(typ string, payload []byte)
	goal     func(slot int)
	released func(slot int)
	changed  func()

	mu       sync.Mutex
	password string
	// clients counts connections per slot, any client kind, ours excluded. Part packets carry no
	// tags, so "online" means at least one client of any kind is on that slot.
	clients map[int]int
	status  map[int]int
	// lost is when the connection dropped, zero while connected.
	lost time.Time
}

// SetPassword is for a watched room's next reconnection; the current connection stays.
func (o *Observer) SetPassword(roomID, password string) {
	o.mu.Lock()
	w, ok := o.watches[roomID]
	o.mu.Unlock()
	if ok {
		w.mu.Lock()
		w.password = password
		w.mu.Unlock()
	}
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
	w := &watch{cancel: cancel, password: room.Password, clients: map[int]int{}, status: map[int]int{}, record: func(string, []byte) {},
		goal: func(int) {}, released: func(int) {}, changed: func() {}}
	if o.Record != nil {
		w.record = func(typ string, payload []byte) { o.Record(room.ID, typ, payload) }
	}
	if o.Goal != nil {
		w.goal = func(slot int) { o.Goal(room.ID, slot) }
	}
	if o.Released != nil {
		w.released = func(slot int) { o.Released(room.ID, slot) }
	}
	if o.Changed != nil {
		w.changed = func() { o.Changed(room.ID) }
	}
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
		if o.Changed != nil {
			o.Changed(roomID)
		}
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
		w.mu.Lock()
		clear(w.clients)
		if w.lost.IsZero() {
			w.lost = time.Now()
		}
		w.mu.Unlock()
		w.changed()
		select {
		case <-ctx.Done():
			return
		case <-time.After(o.Retry):
		}
		// A room going to sleep closes its socket before its process exits, so only now is it telling.
		if o.Alive != nil && !o.Alive(room.ID) {
			o.Forget(room.ID)
			return
		}
		slog.Warn("observer lost its room, reconnecting", "room", room.ID, "err", err)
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

// unlogged PrintJSON types are only ever sent to us, in reply to our own connection or commands.
var unlogged = []string{"Tutorial", "CommandResult", "AdminCommandResult"}

var errRefused = errors.New("connection refused by the room")

func (w *watch) session(ctx context.Context, room Room) error {
	// Without compression the server sends us a warning, which would land in the event log.
	c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+strconv.Itoa(room.Port),
		&websocket.DialOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return err
	}
	defer func() { _ = c.CloseNow() }()
	// Connected lists every slot; a 67-player room is far past the 32 KiB default.
	c.SetReadLimit(64 << 20)

	w.mu.Lock()
	password := w.password
	w.mu.Unlock()
	connect := map[string]any{
		"cmd": "Connect", "name": room.SlotName, "game": "", "password": password,
		"tags": []string{"Tracker"}, "items_handling": 0, "uuid": "ilots-manager", "slot_data": false,
		"version": map[string]any{"major": 0, "minor": 6, "build": 8, "class": "Version"},
	}
	if err := wsjson.Write(ctx, c, []any{connect}); err != nil {
		return err
	}

	team, self, skippedSelf := 0, 0, false
	for {
		var raws []json.RawMessage
		if err := wsjson.Read(ctx, c, &raws); err != nil {
			return err
		}
		for _, raw := range raws {
			var p packet
			if err := json.Unmarshal(raw, &p); err != nil {
				return err
			}
			switch p.Cmd {
			case "ConnectionRefused":
				return fmt.Errorf("%w: %v", errRefused, p.Errors)
			case "Connected":
				team, self = p.Team, p.Slot
				w.reportGap()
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
				// The server announces our own join too; it isn't a player.
				if p.Type == "Join" && p.Slot == self && !skippedSelf && slices.Contains(p.Tags, "Tracker") {
					skippedSelf = true
					continue
				}
				if p.Type == "Release" && p.Team == team {
					w.released(p.Slot)
				}
				if !slices.Contains(unlogged, p.Type) {
					w.record(cmp.Or(p.Type, "Text"), raw)
				}
				if p.Team != team || (p.Type != "Join" && p.Type != "Part") {
					continue
				}
				w.mu.Lock()
				if p.Type == "Join" {
					w.clients[p.Slot]++
				} else if w.clients[p.Slot] > 0 {
					w.clients[p.Slot]--
				}
				w.mu.Unlock()
				w.changed()
			}
		}
	}
}

// reportGap logs, once back in the room, how long events went unrecorded.
func (w *watch) reportGap() {
	w.mu.Lock()
	lost := w.lost
	w.lost = time.Time{}
	w.mu.Unlock()
	if lost.IsZero() {
		return
	}
	now := time.Now()
	text := fmt.Sprintf("The tracker lost the room for %s: what happened meanwhile is not in this feed.",
		now.Sub(lost).Round(time.Second))
	payload, _ := json.Marshal(map[string]any{"data": []map[string]string{{"text": text}},
		"from": lost.UnixMilli(), "to": now.UnixMilli()})
	w.record("ObserverGap", payload)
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
	reached := status == clientGoal && w.status[slot] != clientGoal
	w.status[slot] = status
	w.mu.Unlock()
	if reached {
		w.goal(slot)
	}
	w.changed()
}
