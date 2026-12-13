package main

import (
	"fmt"
	"slices"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

//go:wasmexport on_command
func onCommand() int32 {
	var in sdk.CommandInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	var actions []sdk.Action
	for _, r := range rows(load(), in.Room) {
		group := slices.ContainsFunc(in.Room.Slots, func(s sdk.Slot) bool { return s.Slot == r.Slot && s.Type == "group" })
		if !group {
			actions = append(actions, sdk.Reply(fmt.Sprintf("%s: %d received, %d sent", r.Name, r.Received, r.Sent)))
		}
	}
	if len(actions) == 0 {
		actions = append(actions, sdk.Reply("No trap has been sent yet."))
	}
	_ = pdk.OutputJSON(actions)
	return 0
}
