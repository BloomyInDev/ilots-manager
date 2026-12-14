// Who helped whom: how many items each player found for each of the others.
package main

import (
	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

type tally struct {
	// Sent maps a sender slot to a receiver slot to how many went between them.
	Sent map[int]map[int]int `json:"sent"`
	// Bulk counts those a release or a collect sent, which are not in Sent.
	Bulk int `json:"bulk"`
}

type state struct {
	Items     tally        `json:"items"`
	Traps     tally        `json:"traps"`
	Released  map[int]bool `json:"released"`
	Collected map[int]bool `json:"collected"`
}

var store = sdk.Store("state", state{Items: tally{Sent: map[int]map[int]int{}}, Traps: tally{Sent: map[int]map[int]int{}},
	Released: map[int]bool{}, Collected: map[int]bool{}})

func init() {
	sdk.Define("Who helped whom", "1.0.0")
	sdk.On(func(_ *sdk.EventCtx, e sdk.ItemSend) {
		store.Update(func(st *state) { st.send(e.Item.Finder, e.Receiver, e.Trap()) })
	})
	sdk.On(func(_ *sdk.EventCtx, e sdk.Release) { store.Update(func(st *state) { st.Released[e.Slot] = true }) })
	sdk.On(func(_ *sdk.EventCtx, e sdk.Collect) { store.Update(func(st *state) { st.Collected[e.Slot] = true }) })
	sdk.Panel(func(in sdk.PanelInput) sdk.Component {
		return helpersPanel(newGrid(store.Load().Items, in.Room, in.Viewer))
	})
	sdk.Page("/", func(r sdk.Request) sdk.Component {
		if r.Query.Get("show") == "traps" {
			return trapsPage(newGrid(store.Load().Traps, r.Room, r.Viewer), r.Room.Base)
		}
		return itemsPage(newGrid(store.Load().Items, r.Room, r.Viewer), r.Room.Base)
	})
}

// send tells a bulk send by what came before it: a release leaves its world nothing to check, and a
// collect leaves nobody anything to find for the collector, so later sends can only be theirs.
func (st *state) send(from, to int, trap bool) {
	if from == to {
		return
	}
	t := &st.Items
	if trap {
		t = &st.Traps
	}
	if st.Released[from] || st.Collected[to] {
		t.Bulk++
		return
	}
	if t.Sent[from] == nil {
		t.Sent[from] = map[int]int{}
	}
	t.Sent[from][to]++
}

func main() {}
