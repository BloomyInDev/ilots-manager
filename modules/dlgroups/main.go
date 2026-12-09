// Deathlink groups: a death only reaches the players in the same group as the sender.
package main

import (
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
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
	g := load()
	var b strings.Builder
	if len(g) == 0 {
		b.WriteString(`<p class="muted">No groups: every death reaches everyone.</p>`)
	} else {
		byGroup := map[string][]string{}
		var names []string
		for _, s := range players(in.Room) {
			if _, ok := byGroup[g[s.Slot]]; !ok {
				names = append(names, g[s.Slot])
			}
			byGroup[g[s.Slot]] = append(byGroup[g[s.Slot]], s.Name)
		}
		slices.Sort(names)
		b.WriteString(`<table><thead><tr><th>Group</th><th>Players</th></tr></thead><tbody>`)
		for _, name := range names {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td></tr>`, html.EscapeString(groupName(name)),
				html.EscapeString(strings.Join(byGroup[name], ", ")))
		}
		b.WriteString(`</tbody></table>`)
	}
	fmt.Fprintf(&b, `<p><a href="%s/">Groups by player</a></p>`, html.EscapeString(in.Room.Base))
	pdk.OutputString(b.String())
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
		_ = pdk.OutputJSON(sdk.Response{Status: 404, HTML: `<p>No such page.</p>`})
		return 0
	}
	g := load()
	var b strings.Builder
	if in.Method == "POST" {
		if !in.Viewer.Manager {
			_ = pdk.OutputJSON(sdk.Response{Status: 403, HTML: `<p>Only the room's owner can change the groups.</p>`})
			return 0
		}
		g = groups{}
		for _, s := range players(in.Room) {
			if name := strings.TrimSpace(firstValue(in.Form["group:"+strconv.Itoa(s.Slot)])); name != "" {
				g[s.Slot] = name
			}
		}
		save(g)
		b.WriteString(`<p class="alert" role="status">Groups saved.</p>`)
	}
	b.WriteString(`<p>A death only reaches the players in the sender's group. Players with no group form
one group together; with no group at all, every death reaches everyone.</p>`)
	if in.Viewer.Manager {
		fmt.Fprintf(&b, `<form class="stack" method="post" action="%s/">`, html.EscapeString(in.Room.Base))
	}
	b.WriteString(`<table><thead><tr><th>Player</th><th>Game</th><th>Group</th></tr></thead><tbody>`)
	for _, s := range players(in.Room) {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>`, html.EscapeString(s.Name), html.EscapeString(s.Game))
		if in.Viewer.Manager {
			fmt.Fprintf(&b, `<input name="group:%d" value="%s" placeholder="Everyone else" aria-label="Group of %s"/>`,
				s.Slot, html.EscapeString(g[s.Slot]), html.EscapeString(s.Name))
		} else {
			b.WriteString(html.EscapeString(groupName(g[s.Slot])))
		}
		b.WriteString(`</td></tr>`)
	}
	b.WriteString(`</tbody></table>`)
	if in.Viewer.Manager {
		b.WriteString(`<button class="btn" type="submit">Save</button></form>`)
	}
	_ = pdk.OutputJSON(sdk.Response{Status: 200, HTML: b.String()})
	return 0
}

func firstValue(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func main() {}
