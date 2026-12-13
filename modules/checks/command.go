package main

import (
	"cmp"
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
	st := load()
	players := slices.DeleteFunc(in.Room.Slots, func(s sdk.Slot) bool { return s.Type != "player" })
	slices.SortStableFunc(players, func(a, b sdk.Slot) int {
		return cmp.Or(cmp.Compare(len(st.Checks[b.Slot]), len(st.Checks[a.Slot])), cmp.Compare(a.Name, b.Name))
	})
	total := 0
	actions := []sdk.Action{{}}
	for _, p := range players {
		n := len(st.Checks[p.Slot])
		total += n
		actions = append(actions, sdk.Reply(fmt.Sprintf("%s: %d", p.Name, n)))
	}
	actions[0] = sdk.Reply(fmt.Sprintf("Checks in this room: %d", total))
	if total == 0 {
		actions = []sdk.Action{sdk.Reply("No checks yet.")}
	}
	_ = pdk.OutputJSON(actions)
	return 0
}
