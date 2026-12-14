// The deathlink counter: counts each player's deaths in a room and announces them in the chat.
package main

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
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

var store = sdk.Store("state", state{Counts: map[string]int{}})

func init() {
	sdk.Define("Deathlink counter", "1.1.0")
	sdk.On(died)
	sdk.OnCommand("deaths", "Deaths per player", deaths)
	sdk.Panel(func(sdk.PanelInput) sdk.Component { return deathsPanel(ranking(store.Load())) })
	sdk.Page("/", func(sdk.Request) sdk.Component { return deathsPage(store.Load()) })
}

func died(c *sdk.EventCtx, e sdk.DeathLink) {
	source := cmp.Or(e.Data.Source, "Someone")
	store.Update(func(st *state) {
		st.Counts[source]++
		st.History = append(st.History, death{Time: c.Time, Source: source, Cause: e.Data.Cause})
		if n := len(st.History); n > historySize {
			st.History = st.History[n-historySize:]
		}
	})
	st := store.Load()
	c.Say("%s's %s death (%d in this room)", source, ordinal(st.Counts[source]), st.total())
}

func deaths(c *sdk.CommandCtx) {
	st := store.Load()
	if len(st.Counts) == 0 {
		c.Reply("Nobody has died yet.")
		return
	}
	c.Reply("Deaths in this room: %d", st.total())
	for _, n := range ranking(st) {
		c.Reply("%s: %d", n.Player, n.Deaths)
	}
}

func (st state) total() int {
	total := 0
	for _, n := range st.Counts {
		total += n
	}
	return total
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

func main() {}
