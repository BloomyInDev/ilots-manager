// Who helped whom: how many items each player found for each of the others.
package main

import (
	"encoding/json"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
	"github.com/bloomyindev/ilots-manager/modules/sdk/render"
)

// flagTrap is NetUtils.ItemClassification.trap as ItemSend carries it.
const flagTrap = 4

type state struct {
	// Sent maps a sender slot to a receiver slot to how many items went between them.
	Sent map[int]map[int]int `json:"sent"`
	// Bulk counts the items a release or a collect sent, which are not in Sent.
	Bulk      int          `json:"bulk"`
	Released  map[int]bool `json:"released"`
	Collected map[int]bool `json:"collected"`
}

func load() state {
	st := state{Sent: map[int]map[int]int{}, Released: map[int]bool{}, Collected: map[int]bool{}}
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
	if from == to || flags&flagTrap != 0 {
		return
	}
	if st.Released[from] || st.Collected[to] {
		st.Bulk++
		return
	}
	if st.Sent[from] == nil {
		st.Sent[from] = map[int]int{}
	}
	st.Sent[from][to]++
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Who helped whom", Version: "1.0.0",
		Events: []string{"ItemSend", "Release", "Collect"}, Panel: true, Routes: true})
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
		Slot      int `json:"slot"`
		Receiving int `json:"receiving"`
		Item      struct {
			Player int `json:"player"`
			Flags  int `json:"flags"`
		} `json:"item"`
	}
	_ = json.Unmarshal(in.Event.Payload, &p)
	st := load()
	switch in.Event.Type {
	case "ItemSend":
		st.send(p.Item.Player, p.Receiving, p.Item.Flags)
	case "Release":
		st.Released[p.Slot] = true
	case "Collect":
		st.Collected[p.Slot] = true
	}
	save(st)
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
	pdk.OutputString(render.HTML(helpersPanel(newGrid(load(), in.Room, in.Viewer), in.Room.Base)))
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
	_ = pdk.OutputJSON(sdk.Response{Status: 200,
		HTML: render.HTML(helpersPage(newGrid(load(), in.Room, in.Viewer)))})
	return 0
}

func main() {}
