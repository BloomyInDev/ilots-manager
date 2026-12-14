package main

import (
	"cmp"
	"fmt"
	"net/url"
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
	// Bulk is how many a release or a collect sent; WithBulk says the counts include them.
	Bulk     int
	WithBulk bool
}

func newGrid(t tally, withBulk bool, room sdk.Room, viewer sdk.Viewer) grid {
	g := grid{WithBulk: withBulk}
	sent, received := sends{}, map[int]bool{}
	include := func(from, to, n int) {
		sent.add(from, to, n)
		received[to] = true
	}
	for from, to := range t.Sent {
		for slot, n := range to {
			include(from, slot, n)
		}
	}
	for from, to := range t.Bulk {
		for slot, n := range to {
			g.Bulk += n
			if withBulk {
				include(from, slot, n)
			}
		}
	}
	for _, s := range room.Slots {
		if received[s.Slot] {
			g.Receivers = append(g.Receivers, slot{s, viewer.Plays(s.Slot)})
		}
	}
	for _, s := range room.Slots {
		to := sent[s.Slot]
		if len(to) == 0 {
			continue
		}
		r := row{slot: slot{s, viewer.Plays(s.Slot)}}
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

func pageURL(base string, traps, bulk bool) string {
	q := url.Values{}
	if traps {
		q.Set("show", "traps")
	}
	if bulk {
		q.Set("bulk", "1")
	}
	u := url.URL{Path: base + "/", RawQuery: q.Encode()}
	return u.String()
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
		verb := "left out"
		if g.WithBulk {
			verb = "included"
		}
		notes = append(notes, count(g.Bulk, noun)+" sent by a release or a collect "+verb+".")
	}
	return strings.Join(notes, " ")
}
