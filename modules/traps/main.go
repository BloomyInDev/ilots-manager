// The trap counter: counts the traps each player has sent and received in a room.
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

// state maps a sender slot to a receiver slot to how many of each trap went between them. The
// key is new in 1.1.0: the old "traps" one has no sender, so re-enabling the module rebuilds it.
type state map[int]map[int]map[string]int

const key = "traps.v2"

func load() state {
	st := state{}
	if data := sdk.KVGet(key); data != nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

func save(st state) {
	data, _ := json.Marshal(st)
	sdk.KVSet(key, data)
}

//go:wasmexport manifest
func manifest() int32 {
	_ = pdk.OutputJSON(sdk.Manifest{Name: "Trap counter", Version: "1.2.0",
		Events: []string{"ItemSend"}, Panel: true,
		Commands: []sdk.Command{{Name: "traps", Help: "Traps received and sent per player"}}})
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
			Player int `json:"player"`
			Flags  int `json:"flags"`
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
		if st[p.Item.Player] == nil {
			st[p.Item.Player] = map[int]map[string]int{}
		}
		if st[p.Item.Player][p.Receiving] == nil {
			st[p.Item.Player][p.Receiving] = map[string]int{}
		}
		st[p.Item.Player][p.Receiving][name]++
		save(st)
	}
	_ = pdk.OutputJSON([]sdk.Action{})
	return 0
}

type row struct {
	Slot     int
	Name     string
	Sent     int
	Received int
	Traps    []trap
}

type trap struct {
	Name  string
	Count int
}

// rows leaves a trap found in its own world out of Sent: it counts as received only.
func rows(st state, room sdk.Room) []row {
	names := map[int]string{}
	for _, s := range room.Slots {
		names[s.Slot] = s.Name
	}
	bySlot := map[int]*row{}
	get := func(slot int) *row {
		if bySlot[slot] == nil {
			bySlot[slot] = &row{Slot: slot, Name: cmp.Or(names[slot], "Slot "+strconv.Itoa(slot))}
		}
		return bySlot[slot]
	}
	received := map[int]map[string]int{}
	for sender, to := range st {
		for receiver, traps := range to {
			if received[receiver] == nil {
				received[receiver] = map[string]int{}
			}
			for name, n := range traps {
				if sender != receiver {
					get(sender).Sent += n
				}
				get(receiver).Received += n
				received[receiver][name] += n
			}
		}
	}
	out := make([]row, 0, len(bySlot))
	for slot, r := range bySlot {
		for name, n := range received[slot] {
			r.Traps = append(r.Traps, trap{name, n})
		}
		slices.SortFunc(r.Traps, func(a, b trap) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name))
		})
		out = append(out, *r)
	}
	slices.SortFunc(out, func(a, b row) int {
		return cmp.Or(cmp.Compare(b.Received, a.Received), cmp.Compare(b.Sent, a.Sent), cmp.Compare(a.Name, b.Name))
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
		pdk.OutputString(`<p class="muted">No trap has been sent yet.</p>`)
		return 0
	}
	var b strings.Builder
	b.WriteString(`<table><thead><tr><th>Player</th><th class="center">Received</th><th class="center">Sent</th><th>Which</th></tr></thead><tbody>`)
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
		fmt.Fprintf(&b, `</td><td class="center">%d</td><td class="center">%d</td><td class="muted">%s</td></tr>`,
			r.Received, r.Sent, strings.Join(which, ", "))
	}
	b.WriteString(`</tbody></table>`)
	pdk.OutputString(b.String())
	return 0
}

func main() {}
