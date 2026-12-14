// The trap counter: counts the traps each player has sent and received in a room.
package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

// state maps a sender slot to a receiver slot to how many of each trap went between them.
type state map[int]map[int]map[string]int

// The key is new in 1.1.0: the old "traps" one has no sender, so re-enabling the module rebuilds it.
var store = sdk.Store("traps.v2", state{})

func init() {
	sdk.Define("Trap counter", "1.2.0")
	sdk.On(func(c *sdk.EventCtx, e sdk.ItemSend) {
		if e.Trap() {
			store.Update(func(st *state) { st.add(e.Item.Finder, e.Receiver, itemName(c.Parts)) })
		}
	})
	sdk.OnCommand("traps", "Traps received and sent per player", totals)
	sdk.Panel(func(in sdk.PanelInput) sdk.Component { return trapsPanel(rows(store.Load(), in.Room), in.Viewer) })
}

func (st state) add(sender, receiver int, name string) {
	if st[sender] == nil {
		st[sender] = map[int]map[string]int{}
	}
	if st[sender][receiver] == nil {
		st[sender][receiver] = map[string]int{}
	}
	st[sender][receiver][name]++
}

func itemName(parts []sdk.Part) string {
	for _, p := range parts {
		if strings.HasPrefix(p.Class, "item") {
			return p.Text
		}
	}
	return "Unknown trap"
}

func totals(c *sdk.CommandCtx) {
	none := true
	for _, r := range rows(store.Load(), c.Room) {
		if s, _ := c.Room.Slot(r.Slot); s.Type != "group" {
			none = false
			c.Reply("%s: %d received, %d sent", r.Name, r.Received, r.Sent)
		}
	}
	if none {
		c.Reply("No trap has been sent yet.")
	}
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
	bySlot := map[int]*row{}
	get := func(slot int) *row {
		if bySlot[slot] == nil {
			s, _ := room.Slot(slot)
			bySlot[slot] = &row{Slot: slot, Name: cmp.Or(s.Name, "Slot "+strconv.Itoa(slot))}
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

// which lists the traps a player received, "Ice Trap ×2, Spin Trap".
func which(traps []trap) string {
	out := make([]string, len(traps))
	for i, t := range traps {
		out[i] = t.Name
		if t.Count > 1 {
			out[i] += fmt.Sprintf(" ×%d", t.Count)
		}
	}
	return strings.Join(out, ", ")
}

func main() {}
