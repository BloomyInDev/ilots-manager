// Checks over time: each player's cumulative checks, drawn only over the time the room was awake
// and recorded, with the busiest hour below.
package main

import (
	"encoding/json"
	"strconv"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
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

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Checks over time", Version: "1.1.0",
		Events: []string{"ItemSend", "RoomWake", "RoomSleep", "ObserverGap"}, Panel: true, Tick: 30,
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
	var p struct {
		Item struct {
			Player int `json:"player"`
		} `json:"item"`
		From int64 `json:"from"`
		To   int64 `json:"to"`
	}
	_ = json.Unmarshal(in.Event.Payload, &p)

	st := load()
	t := in.Event.Time
	switch in.Event.Type {
	case "RoomWake":
		st.wake(t)
	case "RoomSleep":
		st.sleep(t)
	case "ObserverGap":
		st.lose(p.From, p.To)
	case "ItemSend":
		st.check(p.Item.Player, t)
	}
	st.seen(t)
	save(st)
	_ = pdk.OutputJSON([]sdk.Action{})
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
	_ = pdk.OutputJSON([]sdk.Action{})
	return 0
}

//go:wasmexport panel
func panel() int32 {
	var in sdk.PanelInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	st := load()
	if now, err := strconv.ParseInt(string(sdk.KVGet("now")), 10, 64); err == nil {
		st.seen(now)
	}
	pdk.OutputString(render.HTML(checksPanel(st, chartPlayers(st, in.Room, in.Viewer))))
	return 0
}

func main() {}
