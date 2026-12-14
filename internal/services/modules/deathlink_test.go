package modules

import (
	"context"
	"slices"
	"testing"
)

func TestDeathsCommand(t *testing.T) {
	ctx := context.Background()
	h, database, room, lines := setup(t)
	if err := h.Enable(ctx, room, "deathlink"); err != nil {
		t.Fatal(err)
	}
	deaths := h.Command(room.ID, 1, "!deaths")
	if deaths == nil {
		t.Fatal("!deaths went on to MultiServer")
	}
	if got := deaths(ctx); !slices.Equal(got, []string{"Nobody has died yet."}) {
		t.Errorf("before any death: %q", got)
	}
	for _, who := range []string{"Bob", "Alice", "Bob"} {
		h.Dispatch(ctx, room, addEvent(t, database, "DeathLink", `{"cmd":"Bounced","data":{"source":"`+who+`"}}`))
	}
	*lines = nil
	got := h.Command(room.ID, 1, "!deaths")(ctx)
	if want := []string{"Deaths in this room: 3", "Bob: 2", "Alice: 1"}; !slices.Equal(got, want) {
		t.Errorf("!deaths replied %q", got)
	}
	if len(*lines) != 0 {
		t.Errorf("!deaths said %v to the whole room", *lines)
	}
}

// Any client can send a deathlink, in any shape.
func TestMalformedDeathStillCounts(t *testing.T) {
	ctx := context.Background()
	h, database, room, lines := setup(t)
	if err := h.Enable(ctx, room, "deathlink"); err != nil {
		t.Fatal(err)
	}
	h.Dispatch(ctx, room, addEvent(t, database, "DeathLink", `{"data":{"cause":3,"source":"100% Bob"}}`))
	if want := []said{{"abc", "100% Bob's 1st death (1 in this room)"}}; !slices.Equal(*lines, want) {
		t.Errorf("said %v", *lines)
	}
}
