// Checks over time: each player's cumulative checks, drawn only over the time the room was awake
// and recorded, with the busiest hour below. assets/checks.js draws it, from /data and the messages.
package main

import (
	"cmp"
	"embed"
	"slices"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
	"github.com/bloomyindev/ilots-manager/modules/sdk/assets"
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

var store = sdk.Store("state", state{Checks: map[int][]int64{}})

// now is the last tick's, under its own key so that a tick never rewrites the whole state.
var now = sdk.Store("now", int64(0))

//go:embed assets
var files embed.FS

func init() {
	sdk.Define("Checks over time", "2.0.0")
	sdk.On(func(c *sdk.EventCtx, e sdk.ItemSend) {
		record(c, func(st *state) { st.check(e.Item.Finder, c.Time) })
		sdk.Send(checkMessage{N: store.Load().count(), Slot: e.Item.Finder, Time: c.Time})
	})
	sdk.On(func(c *sdk.EventCtx, _ sdk.RoomWake) {
		record(c, func(st *state) { st.wake(c.Time) })
		sdk.Send(reloadMessage{Reload: true})
	})
	sdk.On(func(c *sdk.EventCtx, _ sdk.RoomSleep) {
		record(c, func(st *state) { st.sleep(c.Time) })
		sdk.Send(reloadMessage{Reload: true})
	})
	sdk.On(func(c *sdk.EventCtx, e sdk.ObserverGap) {
		record(c, func(st *state) { st.lose(e.From, e.To) })
		sdk.Send(reloadMessage{Reload: true})
	})
	sdk.OnTick(30, func(c *sdk.TickCtx) {
		now.Save(c.Now)
		sdk.Send(nowMessage{Now: c.Now})
	})
	sdk.OnCommand("checks", "Checks per player", totals)
	sdk.Panel(func(in sdk.PanelInput) sdk.Component { return checksChart(in.Room.Base) })
	sdk.Page("/", func(r sdk.Request) sdk.Component { return checksChart(r.Room.Base) })
	sdk.JSON("/data", func(r sdk.Request) any {
		st := store.Load()
		st.seen(now.Load())
		return newChart(st, r.Room, r.Viewer)
	})
	assets.Serve(files)
	sdk.Scripts("chart.umd.min.js", "checks.js")
}

func record(c *sdk.EventCtx, change func(*state)) {
	store.Update(func(st *state) {
		change(st)
		st.seen(c.Time)
	})
}

func totals(c *sdk.CommandCtx) {
	st := store.Load()
	total := st.count()
	if total == 0 {
		c.Reply("No checks yet.")
		return
	}
	c.Reply("Checks in this room: %d", total)
	players := c.Room.Players()
	slices.SortStableFunc(players, func(a, b sdk.Slot) int {
		return cmp.Or(cmp.Compare(len(st.Checks[b.Slot]), len(st.Checks[a.Slot])), cmp.Compare(a.Name, b.Name))
	})
	for _, p := range players {
		c.Reply("%s: %d", p.Name, len(st.Checks[p.Slot]))
	}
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

func (st state) count() int {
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
	for _, s := range room.Players() {
		checks := append([]int64{}, st.Checks[s.Slot]...)
		slices.Sort(checks)
		out.Players = append(out.Players, player{Slot: s.Slot, Name: s.Name, Total: s.Locations,
			Mine: viewer.Plays(s.Slot), Checks: checks})
	}
	return out
}

func main() {}
