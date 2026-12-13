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

func newGrid(t tally, room sdk.Room, viewer sdk.Viewer) grid {
	received := map[int]bool{}
	for _, to := range t.Sent {
		for slot := range to {
			received[slot] = true
		}
	}
	g := grid{Bulk: t.Bulk}
	for _, s := range room.Slots {
		if received[s.Slot] {
			g.Receivers = append(g.Receivers, slot{s, slices.Contains(viewer.Slots, s.Slot)})
		}
	}
	for _, s := range room.Slots {
		to := t.Sent[s.Slot]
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

// top names everyone tied for the most sent.
func (g grid) top() (names string, total, tied int) {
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

// count is "1 trap" or "3 traps".
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (g grid) notes(noun, excluded string) string {
	notes := []string{excluded}
	if g.links() {
		notes = append(notes, fmt.Sprintf("Names in italics are item links: each %s reaches all the members, and counts once.", noun))
	}
	if g.Bulk > 0 {
		notes = append(notes, count(g.Bulk, noun)+" sent by a release or a collect left out.")
	}
	return strings.Join(notes, " ")
}
