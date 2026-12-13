package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bloomyindev/ilots-manager/modules/sdk"
)

func players(room sdk.Room) []sdk.Slot {
	return slices.DeleteFunc(slices.Clone(room.Slots), func(s sdk.Slot) bool { return s.Type != "player" })
}

func presence(room sdk.RoomState, slot int) sdk.Player {
	for _, p := range room.Players {
		if p.Slot == slot {
			return p
		}
	}
	return sdk.Player{Slot: slot}
}

func left(players []sdk.Slot, room sdk.RoomState) []string {
	lines := []string{""}
	for _, p := range players {
		if !presence(room, p.Slot).Goal {
			lines = append(lines, fmt.Sprintf("%s (%s)", p.Name, p.Game))
		}
	}
	if len(lines) == 1 {
		return []string{"Everyone has reached their goal."}
	}
	lines[0] = fmt.Sprintf("Still playing: %d of %d", len(lines)-1, len(players))
	return lines
}

func goals(st state, players []sdk.Slot, room sdk.RoomState) []string {
	lines := []string{"Goals, by time the room was awake:"}
	for i, g := range st.Goals {
		name := fmt.Sprintf("Slot %d", g.Slot)
		for _, p := range players {
			if p.Slot == g.Slot {
				name = p.Name
			}
		}
		lines = append(lines, fmt.Sprintf("%d. %s: %s", i+1, name, duration(g.Took)))
	}
	// The observer misses a goal reached while it was out of the room.
	for _, p := range players {
		logged := slices.ContainsFunc(st.Goals, func(g goal) bool { return g.Slot == p.Slot })
		if !logged && presence(room, p.Slot).Goal {
			lines = append(lines, p.Name+": time not recorded")
		}
	}
	if len(lines) == 1 {
		return []string{"Nobody has reached their goal yet."}
	}
	return lines
}

func last(st state, in sdk.CommandInput, room sdk.RoomState) []string {
	p, usage := player(in)
	if usage != "" {
		return []string{usage}
	}
	status := "offline"
	if presence(room, p.Slot).Online {
		status = "online"
	}
	t, ok := st.LastCheck[p.Slot]
	if !ok {
		return []string{fmt.Sprintf("%s hasn't sent a check yet, %s now.", p.Name, status)}
	}
	return []string{fmt.Sprintf("%s last sent a check %s ago, %s now.", p.Name, duration(in.Now-t), status)}
}

func session(st state, now int64) []string {
	if st.First == 0 {
		return []string{"Nothing is recorded for this room yet."}
	}
	first := time.UnixMilli(st.First).UTC()
	return []string{
		fmt.Sprintf("Awake for %s.", duration(now-st.Woke)),
		fmt.Sprintf("First opened %s ago, on %s.", duration(now-st.First), first.Format("Jan 2 2006 15:04 UTC")),
	}
}

// player finds the one a command's arguments name, or returns the usage to reply. Two slot names
// may differ only by case, so the exact one wins.
func player(in sdk.CommandInput) (p sdk.Slot, usage string) {
	usage = fmt.Sprintf("Usage: !%s <player>", in.Command)
	if in.Args == "" {
		return p, usage
	}
	all := players(in.Room)
	for _, same := range []func(string) bool{
		func(name string) bool { return name == in.Args },
		func(name string) bool { return strings.EqualFold(name, in.Args) },
	} {
		if i := slices.IndexFunc(all, func(s sdk.Slot) bool { return same(s.Name) }); i >= 0 {
			return all[i], ""
		}
	}
	return p, fmt.Sprintf("No player is named %q. %s", in.Args, usage)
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
