package main

import (
	"encoding/json"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

// state is built from events alone, so a replay rebuilds it. Every time is in Unix ms.
type state struct {
	// First is the oldest event: the first RoomWake, unless the log is older than those.
	First int64 `json:"first"`
	// Woke is the latest RoomWake, or First without one.
	Woke int64 `json:"woke"`
	// Awake is the recorded time before Since; Since is 0 while the room sleeps.
	Awake int64 `json:"awake"`
	Since int64 `json:"since"`
	Seen  int64 `json:"seen"`

	Goals     []goal        `json:"goals"`
	LastCheck map[int]int64 `json:"last_check"`
	Released  map[int]bool  `json:"released"`
	Collected map[int]bool  `json:"collected"`
}

type goal struct {
	Slot int   `json:"slot"`
	Took int64 `json:"took"`
}

func load() state {
	st := state{LastCheck: map[int]int64{}, Released: map[int]bool{}, Collected: map[int]bool{}}
	if data := sdk.KVGet("state"); data != nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

func save(st state) {
	data, _ := json.Marshal(st)
	sdk.KVSet("state", data)
}

func (st *state) open(t int64) {
	if st.First == 0 {
		st.First, st.Woke = t, t
	}
	st.Since, st.Seen = t, t
}

func (st *state) close(t int64) {
	if st.Since != 0 {
		st.Awake += max(0, t-st.Since)
		st.Since = 0
	}
}

func (st *state) wake(t int64) {
	// A room that never logged its sleep crashed: its session ends where it was last seen.
	st.close(st.Seen)
	st.open(t)
	st.Woke = t
}

func (st *state) sleep(t int64) { st.close(t) }

func (st *state) lose(from, to int64) {
	st.close(from)
	st.open(to)
}

// seen opens a session when none is, for logs older than the lifecycle events.
func (st *state) seen(t int64) {
	if st.Since == 0 {
		st.open(t)
	}
	st.Seen = max(st.Seen, t)
}

func (st *state) goal(slot int, t int64) {
	for _, g := range st.Goals {
		if g.Slot == slot {
			return
		}
	}
	st.Goals = append(st.Goals, goal{Slot: slot, Took: st.Awake + t - st.Since})
}

// check skips what the server sent for a player: a release leaves the world nothing to check, and a
// collect leaves nobody anything to find for the collector, so later sends can only be those.
func (st *state) check(finder, receiver int, t int64) {
	if !st.Released[finder] && !st.Collected[receiver] {
		st.LastCheck[finder] = t
	}
}

func (st *state) apply(ev sdk.Event) {
	var p struct {
		Slot      int `json:"slot"`
		Receiving int `json:"receiving"`
		Item      struct {
			Player int `json:"player"`
		} `json:"item"`
		From int64 `json:"from"`
		To   int64 `json:"to"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	t := ev.Time
	switch ev.Type {
	case "RoomWake":
		st.wake(t)
	case "RoomSleep":
		st.sleep(t)
	case "ObserverGap":
		st.lose(p.From, p.To)
	default:
		st.seen(t)
	}
	switch ev.Type {
	case "Goal":
		st.goal(p.Slot, t)
	case "Release":
		st.Released[p.Slot] = true
	case "Collect":
		st.Collected[p.Slot] = true
	case "ItemSend":
		st.check(p.Item.Player, p.Receiving, t)
	}
}
