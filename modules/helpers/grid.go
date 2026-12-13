package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

// tints is how many .tN classes pages.templ defines.
const tints = 5

type slot struct {
	sdk.Slot
	Mine bool
}

type row struct {
	slot
	// Counts is in the order of the grid's Receivers.
	Counts []int
	Total  int
}

// grid has the slots in room order, without those who sent nothing or received nothing.
type grid struct {
	Receivers []slot
	Rows      []row
	Most      int
	Bulk      int
}

func newGrid(st state, room sdk.Room, viewer sdk.Viewer) grid {
	received := map[int]bool{}
	for _, to := range st.Sent {
		for slot := range to {
			received[slot] = true
		}
	}
	g := grid{Bulk: st.Bulk}
	for _, s := range room.Slots {
		if received[s.Slot] {
			g.Receivers = append(g.Receivers, slot{s, slices.Contains(viewer.Slots, s.Slot)})
		}
	}
	for _, s := range room.Slots {
		to := st.Sent[s.Slot]
		if len(to) == 0 {
			continue
		}
		r := row{slot: slot{s, slices.Contains(viewer.Slots, s.Slot)}}
		for _, rec := range g.Receivers {
			n := to[rec.Slot.Slot]
			r.Counts = append(r.Counts, n)
			r.Total += n
			g.Most = max(g.Most, n)
		}
		g.Rows = append(g.Rows, r)
	}
	return g
}

func (g grid) ranking() []row {
	return slices.SortedStableFunc(slices.Values(g.Rows), func(a, b row) int { return cmp.Compare(b.Total, a.Total) })
}

func (g grid) links() bool {
	return slices.ContainsFunc(g.Receivers, slot.link)
}

func (s slot) link() bool { return s.Type == "group" }

func (g grid) tint(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("t%d", (n*tints+g.Most-1)/g.Most)
}

// topHelpers names everyone tied for the most items sent.
func (g grid) topHelpers() (names string, total, tied int) {
	ranked := g.ranking()
	total = ranked[0].Total
	var out []string
	for _, r := range ranked {
		if r.Total == total {
			out = append(out, r.Name)
		}
	}
	return strings.Join(out, ", "), total, len(out)
}

func items(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}
