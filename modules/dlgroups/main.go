// Deathlink groups: a death only reaches the players whose game is in the same group as the sender's.
package main

import (
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

// groups maps a game to its group; a game missing from it is in the unnamed group.
type groups map[string]string

func load() groups {
	g := groups{}
	if data := sdk.KVGet("groups"); data != nil {
		_ = json.Unmarshal(data, &g)
	}
	return g
}

func save(g groups) {
	data, _ := json.Marshal(g)
	sdk.KVSet("groups", data)
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Deathlink groups", Version: "1.0.0", Panel: true, Routes: true,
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
	i := slices.IndexFunc(in.Room.Slots, func(s sdk.Slot) bool { return s.Slot == in.Slot })
	if i < 0 {
		pdk.SetErrorString(fmt.Sprintf("slot %d is not in the room", in.Slot))
		return 1
	}
	group := g[in.Room.Slots[i].Game]
	members := []int{}
	for _, s := range in.Room.Slots {
		if s.Type == "player" && g[s.Game] == group {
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

// games lists the room's games in slot order, each with its players.
func games(room sdk.Room) ([]string, map[string][]string) {
	var order []string
	players := map[string][]string{}
	for _, s := range room.Slots {
		if s.Type != "player" {
			continue
		}
		if _, ok := players[s.Game]; !ok {
			order = append(order, s.Game)
		}
		players[s.Game] = append(players[s.Game], s.Name)
	}
	return order, players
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
		order, _ := games(in.Room)
		byGroup := map[string][]string{}
		var names []string
		for _, game := range order {
			if _, ok := byGroup[g[game]]; !ok {
				names = append(names, g[game])
			}
			byGroup[g[game]] = append(byGroup[g[game]], game)
		}
		slices.Sort(names)
		b.WriteString(`<table><thead><tr><th>Group</th><th>Games</th></tr></thead><tbody>`)
		for _, name := range names {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td></tr>`, html.EscapeString(groupName(name)),
				html.EscapeString(strings.Join(byGroup[name], ", ")))
		}
		b.WriteString(`</tbody></table>`)
	}
	fmt.Fprintf(&b, `<p><a href="%s/">Groups by game</a></p>`, html.EscapeString(in.Room.Base))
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
	order, players := games(in.Room)
	g := load()
	var b strings.Builder
	if in.Method == "POST" {
		if !in.Viewer.Manager {
			_ = pdk.OutputJSON(sdk.Response{Status: 403, HTML: `<p>Only the room's owner can change the groups.</p>`})
			return 0
		}
		g = groups{}
		for _, game := range order {
			if name := strings.TrimSpace(firstValue(in.Form["group:"+game])); name != "" {
				g[game] = name
			}
		}
		save(g)
		b.WriteString(`<p class="alert" role="status">Groups saved.</p>`)
	}
	b.WriteString(`<p>A death only reaches the players whose game is in the sender's group. Games with no
group form one group together; with no group at all, every death reaches everyone.</p>`)
	if in.Viewer.Manager {
		fmt.Fprintf(&b, `<form class="stack" method="post" action="%s/">`, html.EscapeString(in.Room.Base))
	}
	b.WriteString(`<table><thead><tr><th>Game</th><th>Players</th><th>Group</th></tr></thead><tbody>`)
	for _, game := range order {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>`, html.EscapeString(game),
			html.EscapeString(strings.Join(players[game], ", ")))
		if in.Viewer.Manager {
			fmt.Fprintf(&b, `<input name="%s" value="%s" placeholder="Everyone else" aria-label="Group of %s"/>`,
				html.EscapeString("group:"+game), html.EscapeString(g[game]), html.EscapeString(game))
		} else {
			b.WriteString(html.EscapeString(groupName(g[game])))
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
