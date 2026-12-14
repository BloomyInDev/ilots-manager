// Package modules runs the trusted WASM modules of docs/architecture/overview.md (ABI v1) through
// Extism: it feeds them events, renders their panels and routes, and carries out their actions.
package modules

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	extism "github.com/extism/go-sdk"
	"github.com/tetratelabs/wazero"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

// replayPage is how many events an enable reads, and hands to replay, at a time.
const replayPage = 500

var ErrNoSuchModule = errors.New("no such module")

var errClosed = errors.New("modules are shut down")

type Manifest struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Events  []string `json:"events"`
	Panel   bool     `json:"panel"`
	Routes  bool     `json:"routes"`
	// Tick is how often, in seconds, on_tick runs in each awake room; 0 means never.
	Tick int `json:"tick"`
	// BounceTags are the Bounce tags transform_bounce is called for.
	BounceTags []string `json:"bounce_tags"`
	// BounceFailure is the module's own default policy; modules.bounce_failure overrides it.
	BounceFailure Policy `json:"bounce_failure"`
	// Commands are the chat commands on_command answers.
	Commands []Command `json:"commands"`
	// Scripts are the assets the module's pages load, in order.
	Scripts []string `json:"scripts"`
}

// minTick keeps a module from calling itself in a loop in every room.
const minTick = 5

type Module struct {
	// ID is the file name without .wasm: it names the module in URLs and in the DB.
	ID string
	Manifest
	compiled *extism.CompiledPlugin
	// sem serializes calls, so a module's read-modify-write on its storage never interleaves. A
	// channel and not a mutex: a bounce must give up waiting at its own timeout.
	sem chan struct{}

	assets     map[string]Asset
	assetsHash string

	statsMu sync.Mutex
	stats   Stats
}

// recentErrors is how many failures a module's stats keep.
const recentErrors = 20

// Stats count a module's calls since startup.
type Stats struct {
	Calls, Failures int
	// Busy is the time spent in calls.
	Busy time.Duration
	// Errors are the latest failures, newest first.
	Errors []CallError
}

type CallError struct {
	Time   time.Time
	Room   string
	Export string
	Err    string
}

func (m *Module) Stats() Stats {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	st := m.stats
	st.Errors = slices.Clone(st.Errors)
	return st
}

func (m *Module) count(roomID, export string, took time.Duration, err error) {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	m.stats.Calls++
	m.stats.Busy += took
	if err == nil {
		return
	}
	m.stats.Failures++
	m.stats.Errors = slices.Insert(m.stats.Errors, 0, CallError{Time: time.Now(), Room: roomID, Export: export, Err: err.Error()})
	m.stats.Errors = m.stats.Errors[:min(len(m.stats.Errors), recentErrors)]
}

type Host struct {
	DB *db.DB
	// Say types a chat line in a running room; false when it sleeps.
	Say func(roomID, text string) bool
	// TileChanged says the box of a module in a room would now render differently.
	TileChanged func(roomID, module string)
	// Send hands JSON to a module's box on the open pages of a room.
	Send func(roomID, module string, data json.RawMessage)
	// Timeout bounds one export call, so a looping module cannot stall the observer.
	Timeout time.Duration
	// CacheDir keeps the modules' native code between starts; empty compiles them on each.
	CacheDir string
	// Settings is each module's configuration by ID, handed to it as Extism config.
	Settings map[string]map[string]string
	// EnabledByDefault lists the modules EnableDefaults turns on.
	EnabledByDefault []string
	// BounceTimeout bounds one transform_bounce call, waiting for the module included.
	BounceTimeout time.Duration
	// BounceFailure overrides, by module ID, the policy its manifest declares.
	BounceFailure map[string]Policy
	// Describe resolves an event's ids into the text a client would print.
	Describe func(ctx context.Context, ev models.Event) ([]Part, error)
	// Running and Presence answer room_state; Presence is nil for a sleeping room.
	Running  func(roomID string) bool
	Presence func(roomID string) map[int]Presence
	// Locations counts the locations in each slot's world.
	Locations func(ctx context.Context, roomID string) (map[int]int, error)
	// Upstream are MultiServer's own chat commands, Help being their docstring. Set before Load: no
	// module may declare one, and !help lists them after the modules'.
	Upstream []Command

	modules []*Module
	// feeds is each room's *roomFeed by room ID.
	feeds sync.Map
	// closed stops Dispatch once Close has run: rooms still log their sleep during shutdown.
	closed atomic.Bool
	stop   context.CancelFunc
	ticks  sync.WaitGroup
}

// roomFeed makes each event reach a module once, from its replay or live: a replay holds mu, so
// events logged meanwhile wait in Dispatch.
type roomFeed struct {
	mu sync.Mutex
	// replayed is the last event ID each module's replay covered.
	replayed map[string]int64
}

func (h *Host) roomFeed(roomID string) *roomFeed {
	f, _ := h.feeds.LoadOrStore(roomID, &roomFeed{replayed: map[string]int64{}})
	return f.(*roomFeed)
}

// Room is what a module is told about the room it runs for.
type Room struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Base is the URL prefix of the module's routes in this room, without a trailing slash.
	Base  string `json:"base"`
	Slots []Slot `json:"slots"`
}

type Slot struct {
	Slot int    `json:"slot"`
	Name string `json:"name"`
	Game string `json:"game"`
	// Type is "player", or "group" for an item link.
	Type string `json:"type"`
	// Locations is how many the slot's world holds. Only panel and handle_route get it: counting them
	// can wait on the tracker, and a bounce must not.
	Locations int `json:"locations,omitempty"`
}

type Presence struct {
	Online bool `json:"online"`
	Goal   bool `json:"goal"`
}

type playerState struct {
	Slot int `json:"slot"`
	Presence
}

type roomState struct {
	Running bool          `json:"running"`
	Players []playerState `json:"players"`
}

// state is what room_state returns: the room as it is now, whatever event is being handled.
func (h *Host) state(roomID string) roomState {
	st := roomState{Players: []playerState{}}
	if h.Running != nil {
		st.Running = h.Running(roomID)
	}
	var presence map[int]Presence
	if h.Presence != nil {
		presence = h.Presence(roomID)
	}
	slots, err := h.DB.Slots(roomID)
	if err != nil {
		slog.Error("slots of room", "room", roomID, "err", err)
	}
	for _, s := range slots {
		st.Players = append(st.Players, playerState{Slot: s.Slot, Presence: presence[s.Slot]})
	}
	return st
}

// Part is one run of an event's text, ids resolved: Class and Slot as in feed.Part.
type Part struct {
	Text  string `json:"text"`
	Class string `json:"class,omitempty"`
	Slot  int    `json:"slot"`
}

// roomInfo is a room as modules see it, before Base, which depends on the module.
type roomInfo struct {
	room  models.Room
	slots []Slot
}

func (h *Host) roomInfo(room models.Room) roomInfo {
	info := roomInfo{room: room, slots: []Slot{}}
	slots, err := h.DB.Slots(room.ID)
	if err != nil {
		slog.Error("slots of room", "room", room.ID, "err", err)
	}
	for _, s := range slots {
		info.slots = append(info.slots, Slot{Slot: s.Slot, Name: s.Name, Game: s.Game, Type: s.Type})
	}
	return info
}

// pageInfo is roomInfo with each slot's location count.
func (h *Host) pageInfo(ctx context.Context, room models.Room) roomInfo {
	info := h.roomInfo(room)
	if h.Locations == nil {
		return info
	}
	counts, err := h.Locations(ctx, room.ID)
	if err != nil {
		slog.Error("locations of room", "room", room.ID, "err", err)
	}
	for i := range info.slots {
		info.slots[i].Locations = counts[info.slots[i].Slot]
	}
	return info
}

func (r roomInfo) For(module string) Room {
	return Room{ID: r.room.ID, Name: r.room.Name, Base: "/rooms/" + r.room.ID + "/m/" + module, Slots: r.slots}
}

type scopeKey struct{}

type scope struct {
	module, room string
	// quiet drops the tile updates and messages of a replay, and of a panel, which would otherwise ask for itself again.
	quiet bool
}

// Load compiles every *.wasm in dir; a missing dir means no modules.
func (h *Host) Load(ctx context.Context, dir string) error {
	paths, err := filepath.Glob(filepath.Join(dir, "*.wasm"))
	if err != nil {
		return err
	}
	extism.SetLogLevel(extism.LogLevelInfo)
	for _, path := range paths {
		m, err := h.compile(ctx, path)
		if err != nil {
			return fmt.Errorf("module %s: %w", filepath.Base(path), err)
		}
		h.modules = append(h.modules, m)
		slog.Info("module loaded", "module", m.ID, "name", m.Name, "version", m.Version)
	}
	for id := range h.Settings {
		if _, err := h.module(id); err != nil {
			slog.Warn("settings for a module that is not loaded", "module", id)
		}
	}
	for _, id := range h.EnabledByDefault {
		if _, err := h.module(id); err != nil {
			slog.Warn("module enabled by default is not loaded", "module", id)
		}
	}
	for id := range h.BounceFailure {
		if _, err := h.module(id); err != nil {
			slog.Warn("bounce_failure for a module that is not loaded", "module", id)
		}
	}
	for _, m := range h.modules {
		if len(m.BounceTags) > 0 {
			policy, from := h.policy(m)
			slog.Info("module transforms bounces", "module", m.ID, "tags", m.BounceTags, "on_failure", policy, "from", from)
		}
		for _, other := range h.modules {
			for _, c := range m.Commands {
				if other.ID > m.ID && declares(other, c.Name) {
					slog.Warn("two modules declare a chat command; a room can enable only one", "command", c.Name, "modules", []string{m.ID, other.ID})
				}
			}
		}
	}
	return nil
}

func (h *Host) compile(ctx context.Context, path string) (*Module, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSuffix(filepath.Base(path), ".wasm")
	manifest := extism.Manifest{Wasm: []extism.Wasm{extism.WasmData{Data: data}},
		Timeout: uint64(h.Timeout.Milliseconds()), Config: h.Settings[id]}
	compiled, err := h.native(ctx, manifest)
	if err != nil {
		return nil, err
	}
	m := &Module{ID: id, compiled: compiled, sem: make(chan struct{}, 1)}
	out, err := m.call(ctx, "", "manifest", nil)
	if err == nil {
		err = json.Unmarshal(out, &m.Manifest)
	}
	if err != nil {
		_ = compiled.Close(ctx)
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	if len(m.Events) > 0 {
		ok, err := m.exports(ctx, "replay")
		if err == nil && !ok {
			err = errors.New("it asks for events but does not export replay")
		}
		if err != nil {
			_ = compiled.Close(ctx)
			return nil, err
		}
	}
	if err := m.loadAssets(ctx); err != nil {
		_ = compiled.Close(ctx)
		return nil, fmt.Errorf("read assets: %w", err)
	}
	m.Name = cmp.Or(m.Name, m.ID)
	if err := h.checkCommands(m.Commands); err != nil {
		_ = compiled.Close(ctx)
		return nil, err
	}
	if m.BounceFailure != "" && m.BounceFailure != FailOpen && m.BounceFailure != FailClosed {
		slog.Warn("module declares an unknown bounce_failure; using open", "module", m.ID, "policy", m.BounceFailure)
		m.BounceFailure = ""
	}
	if m.Tick > 0 && m.Tick < minTick {
		slog.Warn("module tick raised to the minimum", "module", m.ID, "tick", m.Tick, "min", minTick)
		m.Tick = minTick
	}
	return m, nil
}

// native compiles a module, through the cache when it can: wazero fails on a damaged entry or a full
// disk, which must not keep the server from starting.
func (h *Host) native(ctx context.Context, manifest extism.Manifest) (*extism.CompiledPlugin, error) {
	runtime := wazero.NewRuntimeConfig().WithCloseOnContextDone(true)
	if h.CacheDir != "" {
		// One per module: modules sharing a cache also share their compiled code in memory, so closing
		// one could break another.
		cache, err := wazero.NewCompilationCacheWithDir(h.CacheDir)
		if err == nil {
			var compiled *extism.CompiledPlugin
			compiled, err = extism.NewCompiledPlugin(ctx, manifest,
				extism.PluginConfig{EnableWasi: true, RuntimeConfig: runtime.WithCompilationCache(cache)}, h.hostFunctions())
			if err == nil {
				return compiled, nil
			}
		}
		slog.Warn("module compiled without its cache; deleting the folder is safe", "dir", h.CacheDir, "err", err)
	}
	return extism.NewCompiledPlugin(ctx, manifest, extism.PluginConfig{EnableWasi: true, RuntimeConfig: runtime}, h.hostFunctions())
}

func (h *Host) Close(ctx context.Context) {
	h.closed.Store(true)
	if h.stop != nil {
		h.stop()
		h.ticks.Wait()
	}
	for _, m := range h.modules {
		m.sem <- struct{}{}
		if m.compiled != nil {
			_ = m.compiled.Close(ctx)
			m.compiled = nil
		}
		<-m.sem
	}
}

func (h *Host) Modules() []*Module { return h.modules }

func (h *Host) module(id string) (*Module, error) {
	for _, m := range h.modules {
		if m.ID == id {
			return m, nil
		}
	}
	return nil, ErrNoSuchModule
}

func (m *Module) exports(ctx context.Context, name string) (bool, error) {
	plugin, err := m.compiled.Instance(ctx, extism.PluginInstanceConfig{ModuleConfig: wazero.NewModuleConfig()})
	if err != nil {
		return false, err
	}
	defer func() { _ = plugin.Close(ctx) }()
	return plugin.FunctionExists(name), nil
}

// call runs one export in a fresh instance: module memory never carries state from room to room.
func (m *Module) call(ctx context.Context, roomID, export string, input any) ([]byte, error) {
	var data []byte
	if input != nil {
		var err error
		if data, err = json.Marshal(input); err != nil {
			return nil, err
		}
	}
	select {
	case m.sem <- struct{}{}:
	case <-ctx.Done():
		m.count(roomID, export, 0, ctx.Err())
		return nil, ctx.Err()
	}
	defer func() { <-m.sem }()
	if m.compiled == nil {
		return nil, errClosed
	}
	ctx = context.WithValue(ctx, scopeKey{}, scope{module: m.ID, room: roomID, quiet: export == "replay" || export == "panel"})
	plugin, err := m.compiled.Instance(ctx, extism.PluginInstanceConfig{ModuleConfig: wazero.NewModuleConfig()})
	if err != nil {
		return nil, err
	}
	defer func() { _ = plugin.Close(ctx) }()
	plugin.SetLogger(func(level extism.LogLevel, msg string) {
		slog.Info("module log", "module", m.ID, "room", roomID, "level", level.String(), "msg", msg)
	})
	start := time.Now()
	_, out, err := plugin.CallWithContext(ctx, export, data)
	m.count(roomID, export, time.Since(start), err)
	return out, err
}

func (h *Host) hostFunctions() []extism.HostFunction {
	kvGet := extism.NewHostFunctionWithStack("kv_get",
		func(ctx context.Context, p *extism.CurrentPlugin, stack []uint64) {
			sc, _ := ctx.Value(scopeKey{}).(scope)
			key, err := p.ReadString(stack[0])
			stack[0] = 0
			if err != nil {
				return
			}
			v, err := h.DB.KVGet(sc.module, sc.room, key)
			if err != nil {
				slog.Error("module kv_get", "module", sc.module, "room", sc.room, "err", err)
				return
			}
			if v != nil {
				stack[0], _ = p.WriteBytes(v)
			}
		}, []extism.ValueType{extism.ValueTypePTR}, []extism.ValueType{extism.ValueTypePTR})
	kvSet := extism.NewHostFunctionWithStack("kv_set",
		func(ctx context.Context, p *extism.CurrentPlugin, stack []uint64) {
			sc, _ := ctx.Value(scopeKey{}).(scope)
			key, err1 := p.ReadString(stack[0])
			value, err2 := p.ReadBytes(stack[1])
			if err := errors.Join(err1, err2); err != nil {
				return
			}
			if err := h.DB.KVSet(sc.module, sc.room, key, value); err != nil {
				slog.Error("module kv_set", "module", sc.module, "room", sc.room, "err", err)
				return
			}
			// A script follows its box's changes itself, through send.
			if m, err := h.module(sc.module); err == nil && !sc.quiet && len(m.Scripts) == 0 {
				h.tileChanged(sc.room, sc.module)
			}
		}, []extism.ValueType{extism.ValueTypePTR, extism.ValueTypePTR}, nil)
	send := extism.NewHostFunctionWithStack("send",
		func(ctx context.Context, p *extism.CurrentPlugin, stack []uint64) {
			sc, _ := ctx.Value(scopeKey{}).(scope)
			data, err := p.ReadBytes(stack[0])
			if err != nil || sc.quiet || h.Send == nil {
				return
			}
			if !json.Valid(data) {
				slog.Warn("module sent something that is not JSON", "module", sc.module, "room", sc.room)
				return
			}
			h.Send(sc.room, sc.module, slices.Clone(data))
		}, []extism.ValueType{extism.ValueTypePTR}, nil)
	roomState := extism.NewHostFunctionWithStack("room_state",
		func(ctx context.Context, p *extism.CurrentPlugin, stack []uint64) {
			sc, _ := ctx.Value(scopeKey{}).(scope)
			data, _ := json.Marshal(h.state(sc.room))
			stack[0], _ = p.WriteBytes(data)
		}, nil, []extism.ValueType{extism.ValueTypePTR})
	return []extism.HostFunction{kvGet, kvSet, roomState, send}
}

func (h *Host) tileChanged(roomID, module string) {
	if m, err := h.module(module); err == nil && m.Panel && h.TileChanged != nil {
		h.TileChanged(roomID, module)
	}
}

type eventInput struct {
	Room  Room  `json:"room"`
	Event event `json:"event"`
}

type replayInput struct {
	Room   Room    `json:"room"`
	Events []event `json:"events"`
}

type event struct {
	ID      int64           `json:"id"`
	Time    int64           `json:"ts"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
	Text    string          `json:"text"`
	Parts   []Part          `json:"parts"`
}

func (h *Host) event(ctx context.Context, ev models.Event) event {
	out := event{ID: ev.ID, Time: ev.Time.UnixMilli(), Type: ev.Type, Payload: ev.Payload, Parts: []Part{}}
	if h.Describe == nil {
		return out
	}
	parts, err := h.Describe(ctx, ev)
	if err != nil {
		slog.Error("describe event", "room", ev.RoomID, "event", ev.ID, "err", err)
		return out
	}
	var text strings.Builder
	for _, p := range parts {
		text.WriteString(p.Text)
	}
	out.Text, out.Parts = text.String(), parts
	return out
}

type action struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Dispatch hands one new event to every module the room enabled that asked for its type.
func (h *Host) Dispatch(ctx context.Context, room models.Room, ev models.Event) {
	if h.closed.Load() {
		return
	}
	f := h.roomFeed(room.ID)
	f.mu.Lock()
	defer f.mu.Unlock()
	enabled, err := h.DB.EnabledModules(room.ID)
	if err != nil {
		slog.Error("modules of room", "room", room.ID, "err", err)
		return
	}
	var info *roomInfo
	var e event
	for _, m := range h.modules {
		if slices.Contains(enabled, m.ID) && slices.Contains(m.Events, ev.Type) && ev.ID > f.replayed[m.ID] {
			if info == nil {
				i := h.roomInfo(room)
				info, e = &i, h.event(ctx, ev)
			}
			h.feed(ctx, m, *info, e)
		}
	}
}

func (h *Host) feed(ctx context.Context, m *Module, info roomInfo, e event) {
	room := info.room
	out, err := m.call(ctx, room.ID, "on_event", eventInput{Room: info.For(m.ID), Event: e})
	if err != nil {
		slog.Error("module on_event", "module", m.ID, "room", room.ID, "err", err)
		return
	}
	h.act(m, room, out)
}

// act carries out the actions an export returned.
func (h *Host) act(m *Module, room models.Room, out []byte) {
	var actions []action
	if len(out) > 0 {
		if err := json.Unmarshal(out, &actions); err != nil {
			slog.Error("module actions", "module", m.ID, "room", room.ID, "err", err)
			return
		}
	}
	for _, a := range actions {
		h.do(m, room, a)
	}
}

// StartTicks calls on_tick on each module that asked for it, in every awake room that enabled it,
// until Close.
func (h *Host) StartTicks(awake func() []string) {
	ctx, cancel := context.WithCancel(context.Background())
	h.stop = cancel
	for _, m := range h.modules {
		if m.Tick > 0 {
			h.ticks.Go(func() { h.tickLoop(ctx, m, awake) })
		}
	}
}

func (h *Host) tickLoop(ctx context.Context, m *Module, awake func() []string) {
	t := time.NewTicker(time.Duration(m.Tick) * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			for _, id := range awake() {
				h.tick(ctx, m, id, now)
			}
		}
	}
}

func (h *Host) tick(ctx context.Context, m *Module, roomID string, now time.Time) {
	enabled, err := h.DB.EnabledModules(roomID)
	if err != nil || !slices.Contains(enabled, m.ID) {
		return
	}
	room, err := h.DB.Room(roomID)
	if err != nil {
		return
	}
	out, err := m.call(ctx, roomID, "on_tick", map[string]any{"room": h.roomInfo(room).For(m.ID), "now": now.UnixMilli()})
	if err != nil {
		slog.Error("module on_tick", "module", m.ID, "room", roomID, "err", err)
		return
	}
	h.act(m, room, out)
}

func (h *Host) do(m *Module, room models.Room, a action) {
	switch a.Type {
	case "reply":
		slog.Warn("module replied outside a chat command", "module", m.ID, "room", room.ID)
	case "say":
		// MultiServer's console runs a line starting with "/" as a command: never let a module do that.
		text := strings.TrimLeft(strings.Join(strings.Fields(a.Text), " "), "/")
		if text != "" && h.Say != nil {
			h.Say(room.ID, text)
		}
	default:
		slog.Warn("module asked for an unknown action", "module", m.ID, "room", room.ID, "action", a.Type)
	}
}

// Enabled lists the modules a room turned on.
func (h *Host) Enabled(roomID string) ([]*Module, error) {
	ids, err := h.DB.EnabledModules(roomID)
	if err != nil {
		return nil, err
	}
	var out []*Module
	for _, m := range h.modules {
		if slices.Contains(ids, m.ID) {
			out = append(out, m)
		}
	}
	return out, nil
}

// Enable starts the module afresh for the room: its storage is cleared, then it replays the room's
// whole event log. It stays off until that is done, and when it fails.
func (h *Host) Enable(ctx context.Context, room models.Room, id string) error {
	m, err := h.module(id)
	if err != nil {
		return err
	}
	f := h.roomFeed(room.ID)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := h.commandClash(m, room.ID); err != nil {
		return err
	}
	if err := h.DB.DisableModule(room.ID, m.ID); err != nil {
		return err
	}
	if err := h.DB.KVClear(m.ID, room.ID); err != nil {
		return err
	}
	if len(m.Events) > 0 {
		last, err := h.replay(ctx, m, room)
		if err != nil {
			return fmt.Errorf("replay: %w", err)
		}
		f.replayed[m.ID] = last
	}
	if err := h.DB.EnableModule(room.ID, m.ID); err != nil {
		return err
	}
	h.tileChanged(room.ID, m.ID)
	return nil
}

// replay returns the ID of the last event it read.
func (h *Host) replay(ctx context.Context, m *Module, room models.Room) (int64, error) {
	info := h.roomInfo(room).For(m.ID)
	for last := int64(0); ; {
		events, err := h.DB.EventsFrom(room.ID, last, replayPage)
		if err != nil {
			return 0, err
		}
		var batch []event
		for _, ev := range events {
			if slices.Contains(m.Events, ev.Type) {
				batch = append(batch, h.event(ctx, ev))
			}
		}
		if len(batch) > 0 {
			if _, err := m.call(ctx, room.ID, "replay", replayInput{Room: info, Events: batch}); err != nil {
				return 0, err
			}
		}
		if len(events) > 0 {
			last = events[len(events)-1].ID
		}
		if len(events) < replayPage {
			return last, nil
		}
	}
}

// EnableDefaults turns on the modules enabled by default, for a room just created.
func (h *Host) EnableDefaults(ctx context.Context, room models.Room) error {
	for _, id := range h.EnabledByDefault {
		if _, err := h.module(id); err != nil {
			continue
		}
		err := h.Enable(ctx, room, id)
		if errors.Is(err, ErrCommandTaken) {
			slog.Warn("module enabled by default left off", "module", id, "room", room.ID, "err", err)
			continue
		}
		if err != nil {
			return fmt.Errorf("module %s: %w", id, err)
		}
	}
	return nil
}

func (h *Host) Disable(roomID, id string) error {
	if _, err := h.module(id); err != nil {
		return err
	}
	f := h.roomFeed(roomID)
	f.mu.Lock()
	defer f.mu.Unlock()
	return h.DB.DisableModule(roomID, id)
}

type Panel struct {
	Module *Module
	HTML   string
}

// Viewer is who looks at a panel or a route.
type Viewer struct {
	// Manager is the room's owner or an admin.
	Manager bool `json:"manager"`
	// Slots are the ones the viewer said they play, on the room page.
	Slots []int `json:"slots"`
}

// Panels renders the room page boxes of the room's modules, except the hidden IDs; one that fails is left out.
func (h *Host) Panels(ctx context.Context, room models.Room, viewer Viewer, hidden ...string) []Panel {
	mods, err := h.Enabled(room.ID)
	if err != nil {
		slog.Error("modules of room", "room", room.ID, "err", err)
		return nil
	}
	var panels []Panel
	info := h.pageInfo(ctx, room)
	for _, m := range mods {
		if !m.Panel || slices.Contains(hidden, m.ID) {
			continue
		}
		out, err := m.call(ctx, room.ID, "panel", map[string]any{"room": info.For(m.ID), "viewer": viewer})
		if err != nil {
			slog.Error("module panel", "module", m.ID, "room", room.ID, "err", err)
			continue
		}
		panels = append(panels, Panel{Module: m, HTML: string(out)})
	}
	return panels
}

// Panel renders one enabled module's box; ErrNoSuchModule when it has none.
func (h *Host) Panel(ctx context.Context, room models.Room, id string, viewer Viewer) (string, error) {
	mods, err := h.Enabled(room.ID)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(mods, func(m *Module) bool { return m.ID == id && m.Panel })
	if i < 0 {
		return "", ErrNoSuchModule
	}
	out, err := mods[i].call(ctx, room.ID, "panel", map[string]any{"room": h.pageInfo(ctx, room).For(id), "viewer": viewer})
	return string(out), err
}

type Request struct {
	Method string              `json:"method"`
	Path   string              `json:"path"`
	Query  map[string][]string `json:"query"`
	Form   map[string][]string `json:"form"`
	Room   Room                `json:"room"`
	Viewer Viewer              `json:"viewer"`
}

type Response struct {
	Status int    `json:"status"`
	HTML   string `json:"html"`
	// ContentType, when set, has Body sent as is, with no page around it.
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
}

// Route returns ErrNoSuchModule for a module the room did not enable or that has no routes.
func (h *Host) Route(ctx context.Context, room models.Room, id string, req Request) (*Module, Response, error) {
	mods, err := h.Enabled(room.ID)
	if err != nil {
		return nil, Response{}, err
	}
	i := slices.IndexFunc(mods, func(m *Module) bool { return m.ID == id && m.Routes })
	if i < 0 {
		return nil, Response{}, ErrNoSuchModule
	}
	m := mods[i]
	req.Room = h.pageInfo(ctx, room).For(m.ID)
	out, err := m.call(ctx, room.ID, "handle_route", req)
	if err != nil {
		return m, Response{}, err
	}
	var resp Response
	if err := json.Unmarshal(out, &resp); err != nil {
		return m, Response{}, err
	}
	resp.Status = cmp.Or(resp.Status, 200)
	return m, resp, nil
}
