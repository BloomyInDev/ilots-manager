// The general commands: chat commands about players and the room, answered to the sender only.
package main

import (
	"encoding/json"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

var commands = []sdk.Command{
	{Name: "left", Help: "Players who haven't reached their goal"},
	{Name: "goals", Help: "Goals in order, with the time each took"},
	{Name: "last", Args: "<player>", Help: "When a player last sent a check"},
	{Name: "session", Help: "How long the room has been awake"},
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "General commands", Version: "1.0.0",
		Events:   []string{"ItemSend", "Goal", "Release", "Collect", "Join", "RoomWake", "RoomSleep", "ObserverGap"},
		Commands: commands})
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
	default:
		st.seen(t)
	}
	switch in.Event.Type {
	case "Goal":
		st.goal(p.Slot, t)
	case "Release":
		st.Released[p.Slot] = true
	case "Collect":
		st.Collected[p.Slot] = true
	case "ItemSend":
		st.check(p.Item.Player, p.Receiving, t)
	}
	save(st)
	_ = pdk.OutputJSON([]sdk.Action{})
	return 0
}

//go:wasmexport on_command
func onCommand() int32 {
	var in sdk.CommandInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	var lines []string
	switch in.Command {
	case "left":
		lines = left(players(in.Room), sdk.State())
	case "goals":
		lines = goals(load(), players(in.Room), sdk.State())
	case "last":
		lines = last(load(), in, sdk.State())
	case "session":
		lines = session(load(), in.Now)
	}
	actions := make([]sdk.Action, len(lines))
	for i, l := range lines {
		actions[i] = sdk.Reply(l)
	}
	_ = pdk.OutputJSON(actions)
	return 0
}

func main() {}
