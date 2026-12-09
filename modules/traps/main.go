// The trap counter: counts the traps each player has received in a room.
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/extism/go-pdk"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

// flagTrap is NetUtils.ItemClassification.trap as ItemSend carries it.
const flagTrap = 4

// state maps a receiving slot to how many of each trap it got.
type state map[int]map[string]int

func load() state {
	st := state{}
	if data := sdk.KVGet("traps"); data != nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

func save(st state) {
	data, _ := json.Marshal(st)
	sdk.KVSet("traps", data)
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Trap counter", Version: "1.0.0",
		Events: []string{"ItemSend"}, Panel: true})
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
		Receiving int `json:"receiving"`
		Item      struct {
			Flags int `json:"flags"`
		} `json:"item"`
	}
	_ = json.Unmarshal(in.Event.Payload, &p)
	if p.Item.Flags&flagTrap != 0 {
		name := "Unknown trap"
		for _, part := range in.Event.Parts {
			if strings.HasPrefix(part.Class, "item") {
				name = part.Text
				break
			}
		}
		st := load()
		if st[p.Receiving] == nil {
			st[p.Receiving] = map[string]int{}
		}
		st[p.Receiving][name]++
		save(st)
	}
	_ = pdk.OutputJSON([]sdk.Action{})
	return 0
}

type row struct {
	Slot  int
	Name  string
	Total int
	Traps []trap
}

type trap struct {
	Name  string
	Count int
}

func rows(st state, room sdk.Room) []row {
	names := map[int]string{}
	for _, s := range room.Slots {
		names[s.Slot] = s.Name
	}
	out := make([]row, 0, len(st))
	for slot, traps := range st {
		r := row{Slot: slot, Name: cmp.Or(names[slot], "Slot "+strconv.Itoa(slot))}
		for name, n := range traps {
			r.Total += n
			r.Traps = append(r.Traps, trap{name, n})
		}
		slices.SortFunc(r.Traps, func(a, b trap) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name))
		})
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b row) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Name, b.Name))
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
	st := load()
	if len(st) == 0 {
		pdk.OutputString(`<p class="muted">Nobody has received a trap yet.</p>`)
		return 0
	}
	var b strings.Builder
	b.WriteString(`<table><thead><tr><th>Player</th><th class="center">Traps</th><th>Which</th></tr></thead><tbody>`)
	for _, r := range rows(st, in.Room) {
		mine := slices.Contains(in.Viewer.Slots, r.Slot)
		if mine {
			b.WriteString(`<tr class="mine">`)
		} else {
			b.WriteString(`<tr>`)
		}
		b.WriteString(`<td>` + html.EscapeString(r.Name))
		if mine {
			b.WriteString(`<span class="you">you</span>`)
		}
		which := make([]string, len(r.Traps))
		for i, t := range r.Traps {
			which[i] = html.EscapeString(t.Name)
			if t.Count > 1 {
				which[i] += fmt.Sprintf(" ×%d", t.Count)
			}
		}
		fmt.Fprintf(&b, `</td><td class="center">%d</td><td class="muted">%s</td></tr>`, r.Total, strings.Join(which, ", "))
	}
	b.WriteString(`</tbody></table>`)
	pdk.OutputString(b.String())
	return 0
}

func main() {}
