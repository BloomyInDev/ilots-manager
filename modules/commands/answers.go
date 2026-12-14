package main

import (
	"fmt"
	"slices"
	"time"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

func left(c *sdk.CommandCtx) {
	players, now := c.Room.Players(), sdk.State()
	playing := slices.DeleteFunc(slices.Clone(players), func(p sdk.Slot) bool { return now.Player(p.Slot).Goal })
	if len(playing) == 0 {
		c.Reply("Everyone has reached their goal.")
		return
	}
	c.Reply("Still playing: %d of %d", len(playing), len(players))
	for _, p := range playing {
		c.Reply("%s (%s)", p.Name, p.Game)
	}
}

func goals(c *sdk.CommandCtx) {
	st, now := store.Load(), sdk.State()
	// The observer misses a goal reached while it was out of the room.
	missed := slices.DeleteFunc(c.Room.Players(), func(p sdk.Slot) bool {
		logged := slices.ContainsFunc(st.Goals, func(g goal) bool { return g.Slot == p.Slot })
		return logged || !now.Player(p.Slot).Goal
	})
	if len(st.Goals)+len(missed) == 0 {
		c.Reply("Nobody has reached their goal yet.")
		return
	}
	c.Reply("Goals, by time the room was awake:")
	for i, g := range st.Goals {
		name := fmt.Sprintf("Slot %d", g.Slot)
		if p, ok := c.Room.Slot(g.Slot); ok {
			name = p.Name
		}
		c.Reply("%d. %s: %s", i+1, name, duration(g.Took))
	}
	for _, p := range missed {
		c.Reply("%s: time not recorded", p.Name)
	}
}

func last(c *sdk.CommandCtx) {
	p, ok := c.Player()
	if !ok {
		return
	}
	status := "offline"
	if sdk.State().Player(p.Slot).Online {
		status = "online"
	}
	if t, ok := store.Load().LastCheck[p.Slot]; ok {
		c.Reply("%s last sent a check %s ago, %s now.", p.Name, duration(c.Now-t), status)
	} else {
		c.Reply("%s hasn't sent a check yet, %s now.", p.Name, status)
	}
}

func session(c *sdk.CommandCtx) {
	st := store.Load()
	if st.First == 0 {
		c.Reply("Nothing is recorded for this room yet.")
		return
	}
	c.Reply("Awake for %s.", duration(c.Now-st.Woke))
	c.Reply("First opened %s ago, on %s.", duration(c.Now-st.First), time.UnixMilli(st.First).UTC().Format("Jan 2 2006 15:04 UTC"))
}

// duration shows its two largest units, such as "3h 12m".
func duration(ms int64) string {
	s := max(0, ms) / 1000
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	case s < 86400:
		return fmt.Sprintf("%dh %dm", s/3600, s%3600/60)
	}
	return fmt.Sprintf("%dd %dh", s/86400, s%86400/3600)
}
