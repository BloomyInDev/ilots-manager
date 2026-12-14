// Deathlink groups: a death only reaches the players in the same group as the sender.
package main

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

// groups maps a slot to its group; a slot missing from it is in the unnamed group.
type groups map[int]string

var store = sdk.Store("slots", groups{})

func init() {
	sdk.Define("Deathlink groups", "2.0.0")
	sdk.OnBounce([]string{"DeathLink"}, sdk.FailClosed, keepInGroup)
	sdk.Panel(func(in sdk.PanelInput) sdk.Component { return groupsPanel(membership(store.Load(), in.Room)) })
	sdk.Page("/", func(r sdk.Request) sdk.Component {
		return groupsPage(store.Load(), r.Room, r.Viewer.Manager, false)
	})
	sdk.ManagerPost("/", func(r sdk.Request) sdk.Component {
		g := groups{}
		for _, s := range r.Room.Players() {
			if name := strings.TrimSpace(r.Form.Get("group:" + strconv.Itoa(s.Slot))); name != "" {
				g[s.Slot] = name
			}
		}
		store.Save(g)
		return groupsPage(g, r.Room, true, true)
	})
}

func keepInGroup(c *sdk.BounceCtx) error {
	g := store.Load()
	if len(g) == 0 {
		return nil
	}
	if _, ok := c.Room.Slot(c.Slot); !ok {
		return fmt.Errorf("slot %d is not in the room", c.Slot)
	}
	members := []int{}
	for _, s := range c.Room.Players() {
		if g[s.Slot] == g[c.Slot] {
			members = append(members, s.Slot)
		}
	}
	c.Set("slots", members)
	// "and" so that the tags still count: only DeathLink clients of the group receive it.
	c.Set("operator", "and")
	return nil
}

func groupName(name string) string {
	if name == "" {
		return "Everyone else"
	}
	return name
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
	for _, s := range room.Players() {
		byGroup[g[s.Slot]] = append(byGroup[g[s.Slot]], s.Name)
	}
	out := make([]members, 0, len(byGroup))
	for _, name := range slices.Sorted(maps.Keys(byGroup)) {
		out = append(out, members{name, byGroup[name]})
	}
	return out
}

func main() {}
