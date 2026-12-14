// The general commands: chat commands about players and the room, answered to the sender only.
package main

import "github.com/bloomyindev/ilots-manager/modules/sdk"

func init() {
	sdk.Define("General commands", "1.0.0")
	sdk.On(func(c *sdk.EventCtx, _ sdk.RoomWake) { store.Update(func(st *state) { st.wake(c.Time) }) })
	sdk.On(func(c *sdk.EventCtx, _ sdk.RoomSleep) { store.Update(func(st *state) { st.sleep(c.Time) }) })
	sdk.On(func(_ *sdk.EventCtx, e sdk.ObserverGap) { store.Update(func(st *state) { st.lose(e.From, e.To) }) })
	sdk.On(func(c *sdk.EventCtx, _ sdk.Join) { record(c, func(*state) {}) })
	sdk.On(func(c *sdk.EventCtx, e sdk.Goal) { record(c, func(st *state) { st.goal(e.Slot, c.Time) }) })
	sdk.On(func(c *sdk.EventCtx, e sdk.Release) { record(c, func(st *state) { st.Released[e.Slot] = true }) })
	sdk.On(func(c *sdk.EventCtx, e sdk.Collect) { record(c, func(st *state) { st.Collected[e.Slot] = true }) })
	sdk.On(func(c *sdk.EventCtx, e sdk.ItemSend) {
		record(c, func(st *state) { st.check(e.Item.Finder, e.Receiver, c.Time) })
	})
	sdk.OnCommand("left", "Players who haven't reached their goal", left)
	sdk.OnCommand("goals", "Goals in order, with the time each took", goals)
	sdk.OnCommand("last <player>", "When a player last sent a check", last)
	sdk.OnCommand("session", "How long the room has been awake", session)
}

// record is for the events that prove the room was awake.
func record(c *sdk.EventCtx, change func(*state)) {
	store.Update(func(st *state) {
		st.seen(c.Time)
		change(st)
	})
}

func main() {}
