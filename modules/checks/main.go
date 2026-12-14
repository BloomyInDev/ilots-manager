// Checks over time: each player's cumulative checks, drawn only over the time the room was awake
// and recorded, with the busiest hour below. assets/checks.js draws it, from /data and the messages.
package main

import (
	"embed"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
	"github.com/bloomyindev/ilots-manager/modules/sdk/assets"
	"github.com/bloomyindev/ilots-manager/modules/sdk/render"
)

// session is a stretch the observer recorded, Start to End in Unix ms. An open session's End is the
// last time it was seen awake.
type session struct {
	Start int64 `json:"s"`
	End   int64 `json:"e"`
	Open  bool  `json:"o,omitempty"`
}

type state struct {
	Sessions []session `json:"sessions"`
	// Checks maps a slot to the times, in Unix ms, of the locations checked in its world.
	Checks map[int][]int64 `json:"checks"`
}

func load() state {
	var st state
	if data := sdk.KVGet("state"); data != nil {
		_ = json.Unmarshal(data, &st)
	}
	if st.Checks == nil {
		st.Checks = map[int][]int64{}
	}
	return st
}

func save(st state) {
	data, _ := json.Marshal(st)
	sdk.KVSet("state", data)
}

func (st *state) open() *session {
	if n := len(st.Sessions); n > 0 && st.Sessions[n-1].Open {
		return &st.Sessions[n-1]
	}
	return nil
}

func (st *state) wake(t int64) {
	// A room that never logged its sleep crashed: its session ends where it was last seen.
	if s := st.open(); s != nil {
		s.Open = false
	}
	st.Sessions = append(st.Sessions, session{Start: t, End: t, Open: true})
}

func (st *state) sleep(t int64) {
	if s := st.open(); s != nil {
		s.End, s.Open = max(s.End, t), false
	}
}

// lose cuts [from, to] out of every session: nothing was recorded then.
func (st *state) lose(from, to int64) {
	var out []session
	for _, s := range st.Sessions {
		if !s.Open && s.End <= from || s.Start >= to {
			out = append(out, s)
			continue
		}
		if s.Start < from {
			out = append(out, session{Start: s.Start, End: from})
		}
		if s.Open || s.End > to {
			out = append(out, session{Start: to, End: max(s.End, to), Open: s.Open})
		}
	}
	st.Sessions = out
}

// check records a location of slot's world checked at t. A check outside any session opens one, for
// logs older than the lifecycle events.
func (st *state) check(slot int, t int64) {
	if st.open() == nil {
		st.Sessions = append(st.Sessions, session{Start: t, End: t, Open: true})
	}
	st.Checks[slot] = append(st.Checks[slot], t)
}

func (st *state) seen(t int64) {
	if s := st.open(); s != nil {
		s.End = max(s.End, t)
	}
}

type packet struct {
	Item struct {
		Player int `json:"player"`
	} `json:"item"`
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

func parse(ev sdk.Event) packet {
	var p packet
	_ = json.Unmarshal(ev.Payload, &p)
	return p
}

func (st *state) apply(ev sdk.Event, p packet) {
	switch ev.Type {
	case "RoomWake":
		st.wake(ev.Time)
	case "RoomSleep":
		st.sleep(ev.Time)
	case "ObserverGap":
		st.lose(p.From, p.To)
	case "ItemSend":
		st.check(p.Item.Player, ev.Time)
	}
	st.seen(ev.Time)
}

func (st *state) count() int {
	n := 0
	for _, checks := range st.Checks {
		n += len(checks)
	}
	return n
}

// checkMessage tells the open pages about one check. A page that gets any N but the one after its
// own has missed some.
type checkMessage struct {
	N    int   `json:"n"`
	Slot int   `json:"slot"`
	Time int64 `json:"t"`
}

// nowMessage tells them the room is still awake, and reloadMessage that the sessions changed.
type nowMessage struct {
	Now int64 `json:"now"`
}

type reloadMessage struct {
	Reload bool `json:"reload"`
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Checks over time", Version: "2.0.0",
		Events: []string{"ItemSend", "RoomWake", "RoomSleep", "ObserverGap"}, Panel: true, Routes: true, Tick: 30,
		Scripts:  []string{"chart.umd.min.js", "checks.js"},
		Commands: []sdk.Command{{Name: "checks", Help: "Checks per player"}}})
	return 0
}

//go:wasmexport on_event
func onEvent() int32 {
	var in sdk.EventInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	st := load()
	p := parse(in.Event)
	st.apply(in.Event, p)
	save(st)
	if in.Event.Type == "ItemSend" {
		sdk.Send(checkMessage{N: st.count(), Slot: p.Item.Player, Time: in.Event.Time})
	} else {
		sdk.Send(reloadMessage{Reload: true})
	}
	_ = pdk.OutputJSON([]sdk.Action{})
	return 0
}

//go:wasmexport replay
func replay() int32 {
	var in sdk.ReplayInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	st := load()
	for _, ev := range in.Events {
		st.apply(ev, parse(ev))
	}
	save(st)
	return 0
}

// on_tick stores now under its own key, so a tick never rewrites the whole state.
//
//go:wasmexport on_tick
func onTick() int32 {
	var in sdk.TickInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	sdk.KVSet("now", []byte(strconv.FormatInt(in.Now, 10)))
	sdk.Send(nowMessage{Now: in.Now})
	_ = pdk.OutputJSON([]sdk.Action{})
	return 0
}

// player is a line of the chart.
type player struct {
	Slot int    `json:"slot"`
	Name string `json:"name"`
	// Total is how many locations their world holds, 0 when unknown.
	Total  int     `json:"total"`
	Mine   bool    `json:"mine"`
	Checks []int64 `json:"checks"`
}

// chart is everything assets/checks.js draws; N is the last checkMessage's it includes.
type chart struct {
	N        int       `json:"n"`
	Sessions []session `json:"sessions"`
	Players  []player  `json:"players"`
}

func newChart(st state, room sdk.Room, viewer sdk.Viewer) chart {
	out := chart{N: st.count(), Sessions: append([]session{}, st.Sessions...), Players: []player{}}
	for _, s := range room.Slots {
		if s.Type != "player" {
			continue
		}
		checks := append([]int64{}, st.Checks[s.Slot]...)
		slices.Sort(checks)
		out.Players = append(out.Players, player{Slot: s.Slot, Name: s.Name, Total: s.Locations,
			Mine: slices.Contains(viewer.Slots, s.Slot), Checks: checks})
	}
	return out
}

//go:wasmexport panel
func panel() int32 {
	var in sdk.PanelInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	pdk.OutputString(render.HTML(checksChart(in.Room.Base)))
	return 0
}

//go:wasmexport handle_route
func handleRoute() int32 {
	var in sdk.Request
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	switch in.Path {
	case "/":
		_ = pdk.OutputJSON(sdk.Response{Status: 200, HTML: render.HTML(checksChart(in.Room.Base))})
	case "/data":
		st := load()
		if now, err := strconv.ParseInt(string(sdk.KVGet("now")), 10, 64); err == nil {
			st.seen(now)
		}
		data, _ := json.Marshal(newChart(st, in.Room, in.Viewer))
		_ = pdk.OutputJSON(sdk.Response{Status: 200, ContentType: "application/json", Body: string(data)})
	default:
		_ = pdk.OutputJSON(sdk.Response{Status: 404, HTML: render.HTML(noSuchPage())})
	}
	return 0
}

//go:embed assets
var files embed.FS

//go:wasmexport assets
func exportAssets() int32 {
	if err := assets.Output(files); err != nil {
		pdk.SetError(err)
		return 1
	}
	return 0
}

func main() {}
