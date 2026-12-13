// Deathlink groups: a death only reaches the players in the same group as the sender.
package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
	"github.com/bloomyindev/ilots-manager/modules/sdk/render"
)

// groups maps a slot to its group; a slot missing from it is in the unnamed group.
type groups map[int]string

func load() groups {
	g := groups{}
	if data := sdk.KVGet("slots"); data != nil {
		_ = json.Unmarshal(data, &g)
	}
	return g
}

func save(g groups) {
	data, _ := json.Marshal(g)
	sdk.KVSet("slots", data)
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Deathlink groups", Version: "2.0.0", Panel: true, Routes: true,
		BounceTags: []string{"DeathLink"}, BounceFailure: sdk.FailClosed})
	return 0
}

//go:wasmexport transform_bounce
func transformBounce() int32 {
	var in sdk.BounceInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	g := load()
	if len(g) == 0 {
		_ = pdk.OutputJSON(sdk.BounceOutput{Bounce: in.Bounce})
		return 0
	}
	if !slices.ContainsFunc(in.Room.Slots, func(s sdk.Slot) bool { return s.Slot == in.Slot }) {
		pdk.SetErrorString(fmt.Sprintf("slot %d is not in the room", in.Slot))
		return 1
	}
	group := g[in.Slot]
	members := []int{}
	for _, s := range players(in.Room) {
		if g[s.Slot] == group {
			members = append(members, s.Slot)
		}
	}
	var bounce map[string]any
	if err := json.Unmarshal(in.Bounce, &bounce); err != nil {
		pdk.SetError(err)
		return 1
	}
	// "and" so that the tags still count: only DeathLink clients of the group receive it.
	bounce["slots"], bounce["operator"] = members, "and"
	out, _ := json.Marshal(bounce)
	_ = pdk.OutputJSON(sdk.BounceOutput{Bounce: out})
	return 0
}

// players are the room's slots without item link groups, in slot order.
func players(room sdk.Room) []sdk.Slot {
	var out []sdk.Slot
	for _, s := range room.Slots {
		if s.Type == "player" {
			out = append(out, s)
		}
	}
	return out
}

func groupName(name string) string {
	if name == "" {
		return "Everyone else"
	}
	return name
}

//go:wasmexport panel
func panel() int32 {
	var in sdk.PanelInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	pdk.OutputString(render.HTML(groupsPanel(membership(load(), in.Room), in.Room.Base)))
	return 0
}

type members struct {
	Group   string
	Players []string
}

// membership lists the groups by name with their players; it is empty when nobody has a group.
func membership(g groups, room sdk.Room) []members {
	if len(g) == 0 {
		return nil
	}
	byGroup := map[string][]string{}
	for _, s := range players(room) {
		byGroup[g[s.Slot]] = append(byGroup[g[s.Slot]], s.Name)
	}
	out := make([]members, 0, len(byGroup))
	for _, name := range slices.Sorted(maps.Keys(byGroup)) {
		out = append(out, members{name, byGroup[name]})
	}
	return out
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
	g := load()
	saved := false
	if in.Method == "POST" {
		if !in.Viewer.Manager {
			_ = pdk.OutputJSON(sdk.Response{Status: 403, HTML: render.HTML(ownerOnly())})
			return 0
		}
		g = groups{}
		for _, s := range players(in.Room) {
			if name := strings.TrimSpace(firstValue(in.Form["group:"+strconv.Itoa(s.Slot)])); name != "" {
				g[s.Slot] = name
			}
		}
		save(g)
		saved = true
	}
	_ = pdk.OutputJSON(sdk.Response{Status: 200, HTML: render.HTML(groupsPage(g, in.Room, in.Viewer.Manager, saved))})
	return 0
}

func firstValue(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func main() {}
