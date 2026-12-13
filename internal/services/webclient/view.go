package webclient

import (
	"cmp"
	"slices"
	"strings"

	"github.com/bloomyindev/ilots-manager/internal/services/tracker"
)

type Names interface {
	Player(slot int) string
	Item(slot int, id int64) string
	Location(slot int, id int64) string
}

// HintView is the hint helper: the player's points against a hint's cost, and what is still
// worth a hint.
type HintView struct {
	Points, Cost int
	Items        []PickItem
	Locations    []PickLocation
}

// PickItem is an item with copies still to find; Hinted says where the hinted ones are.
type PickItem struct {
	Name, Class  string
	Left, Copies int
	Hinted       string
}

// PickLocation is an unchecked location; Hinted says what it holds once hinted.
type PickLocation struct {
	Name   string
	Hinted string
}

func View(c tracker.Catalog, st State, n Names, slot int) HintView {
	v := HintView{Points: st.Points, Cost: st.Cost()}

	itemHints, locationHints := map[int64][]string{}, map[int64][]string{}
	for _, h := range st.Hints {
		if h.Found {
			continue
		}
		if h.Receiving == slot {
			itemHints[h.Item] = append(itemHints[h.Item],
				n.Location(h.Finding, h.Location)+" in "+n.Player(h.Finding)+"'s world")
		}
		if h.Finding == slot {
			locationHints[h.Location] = append(locationHints[h.Location],
				n.Item(h.Receiving, h.Item)+" for "+n.Player(h.Receiving))
		}
	}

	for _, it := range c.Items {
		left := it.Copies - st.Found[it.ID]
		if left <= 0 {
			continue
		}
		v.Items = append(v.Items, PickItem{Name: it.Name, Class: it.Class, Left: left, Copies: it.Copies,
			Hinted: strings.Join(itemHints[it.ID], "; ")})
	}
	slices.SortStableFunc(v.Items, func(a, b PickItem) int { return cmp.Compare(classRank(a.Class), classRank(b.Class)) })

	for _, loc := range c.Locations {
		if st.Checked[loc.ID] {
			continue
		}
		v.Locations = append(v.Locations, PickLocation{Name: loc.Name, Hinted: strings.Join(locationHints[loc.ID], "; ")})
	}
	return v
}

// classRank lists the items worth a hint first.
func classRank(class string) int {
	switch class {
	case "item progression":
		return 0
	case "item useful":
		return 1
	case "item trap":
		return 3
	}
	return 2
}
