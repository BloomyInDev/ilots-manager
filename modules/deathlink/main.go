// The deathlink counter: counts each player's deaths in a room and announces them in the chat.
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
	"github.com/bloomyindev/ilots-manager/modules/sdk/render"
)

// historySize caps the stored deaths; the counts keep growing past it.
const historySize = 500

type death struct {
	Time   int64  `json:"ts"`
	Source string `json:"source"`
	Cause  string `json:"cause"`
}

type state struct {
	Counts  map[string]int `json:"counts"`
	History []death        `json:"history"`
}

func load() state {
	var st state
	if data := sdk.KVGet("state"); data != nil {
		_ = json.Unmarshal(data, &st)
	}
	if st.Counts == nil {
		st.Counts = map[string]int{}
	}
	return st
}

func save(st state) {
	data, _ := json.Marshal(st)
	sdk.KVSet("state", data)
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Deathlink counter", Version: "1.1.0",
		Events: []string{"DeathLink"}, Panel: true, Routes: true,
		Commands: []sdk.Command{{Name: "deaths", Help: "Deaths per player"}}})
	return 0
}

// add counts the death in ev and returns who died.
func (st *state) add(ev sdk.Event) string {
	var p struct {
		Data struct {
			Source string `json:"source"`
			Cause  string `json:"cause"`
		} `json:"data"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	source := cmp.Or(p.Data.Source, "Someone")
	st.Counts[source]++
	st.History = append(st.History, death{Time: ev.Time, Source: source, Cause: p.Data.Cause})
	if n := len(st.History); n > historySize {
		st.History = st.History[n-historySize:]
	}
	return source
}

//go:wasmexport on_event
func onEvent() int32 {
	var in sdk.EventInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	st := load()
	source := st.add(in.Event)
	save(st)

	total := 0
	for _, n := range st.Counts {
		total += n
	}
	_ = pdk.OutputJSON([]sdk.Action{sdk.Say(fmt.Sprintf("%s's %s death (%d in this room)", source, ordinal(st.Counts[source]), total))})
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
		st.add(ev)
	}
	save(st)
	return 0
}

//go:wasmexport on_command
func onCommand() int32 {
	var in sdk.CommandInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	st := load()
	if len(st.Counts) == 0 {
		_ = pdk.OutputJSON([]sdk.Action{sdk.Reply("Nobody has died yet.")})
		return 0
	}
	total := 0
	for _, n := range st.Counts {
		total += n
	}
	actions := []sdk.Action{sdk.Reply(fmt.Sprintf("Deaths in this room: %d", total))}
	for _, c := range ranking(st) {
		actions = append(actions, sdk.Reply(fmt.Sprintf("%s: %d", c.Player, c.Deaths)))
	}
	_ = pdk.OutputJSON(actions)
	return 0
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

type count struct {
	Player string
	Deaths int
}

func ranking(st state) []count {
	out := make([]count, 0, len(st.Counts))
	for p, n := range st.Counts {
		out = append(out, count{p, n})
	}
	slices.SortFunc(out, func(a, b count) int {
		return cmp.Or(cmp.Compare(b.Deaths, a.Deaths), cmp.Compare(a.Player, b.Player))
	})
	return out
}

//go:wasmexport panel
func panel() int32 {
	var in sdk.PanelInput
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	pdk.OutputString(render.HTML(deathsPanel(ranking(load()))))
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
	_ = pdk.OutputJSON(sdk.Response{Status: 200, HTML: render.HTML(deathsPage(load()))})
	return 0
}

func main() {}
