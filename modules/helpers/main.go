// Who helped whom: how many items each player found for each of the others.
package main

import (
	"encoding/json"
	"slices"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
	"github.com/bloomyindev/ilots-manager/modules/sdk/render"
)

// flagTrap is NetUtils.ItemClassification.trap as ItemSend carries it.
const flagTrap = 4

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

func load() state {
	st := state{Items: tally{Sent: map[int]map[int]int{}}, Traps: tally{Sent: map[int]map[int]int{}},
		Released: map[int]bool{}, Collected: map[int]bool{}}
	if data := sdk.KVGet("state"); data != nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

func save(st state) {
	data, _ := json.Marshal(st)
	sdk.KVSet("state", data)
}

// send tells a bulk send by what came before it: a release leaves its world nothing to check, and a
// collect leaves nobody anything to find for the collector, so later sends can only be theirs.
func (st *state) send(from, to, flags int) {
	if from == to {
		return
	}
	t := &st.Items
	if flags&flagTrap != 0 {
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

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Who helped whom", Version: "1.0.0",
		Events: []string{"ItemSend", "Release", "Collect"}, Panel: true, Routes: true})
	return 0
}

func (st *state) apply(ev sdk.Event) {
	var p struct {
		Slot      int `json:"slot"`
		Receiving int `json:"receiving"`
		Item      struct {
			Player int `json:"player"`
			Flags  int `json:"flags"`
		} `json:"item"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	switch ev.Type {
	case "ItemSend":
		st.send(p.Item.Player, p.Receiving, p.Item.Flags)
	case "Release":
		st.Released[p.Slot] = true
	case "Collect":
		st.Collected[p.Slot] = true
	}
}

//go:wasmexport on_event
func onEvent() int32 {
	var in sdk.EventInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	st := load()
	st.apply(in.Event)
	save(st)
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
		st.apply(ev)
	}
	save(st)
	return 0
}

//go:wasmexport panel
func panel() int32 {
	var in sdk.PanelInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	pdk.OutputString(render.HTML(helpersPanel(newGrid(load().Items, in.Room, in.Viewer))))
	return 0
}

//go:wasmexport handle_route
func handleRoute() int32 {
	var in sdk.Request
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	if in.Path != "/" {
		_ = pdk.OutputJSON(sdk.Response{Status: 404, HTML: render.HTML(noSuchPage())})
		return 0
	}
	st := load()
	page := itemsPage(newGrid(st.Items, in.Room, in.Viewer), in.Room.Base)
	if slices.Contains(in.Query["show"], "traps") {
		page = trapsPage(newGrid(st.Traps, in.Room, in.Viewer), in.Room.Base)
	}
	_ = pdk.OutputJSON(sdk.Response{Status: 200, HTML: render.HTML(page)})
	return 0
}

func main() {}
