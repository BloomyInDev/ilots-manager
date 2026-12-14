package live

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestNotifyCoalesces(t *testing.T) {
	h := New()
	sub, cancel := h.Subscribe("a")
	other, cancelOther := h.Subscribe("b")
	defer cancelOther()
	h.Notify("a")
	h.Notify("a")
	<-sub.C
	select {
	case <-sub.C:
		t.Error("two notifications before a read gave two signals")
	default:
	}
	select {
	case <-other.C:
		t.Error("another room's page was notified")
	default:
	}
	cancel()
	h.Notify("a")
	if len(h.subs["a"]) != 0 {
		t.Error("a cancelled subscription stayed")
	}
	h.Close()
	h.Close()
	<-h.Done()
}

func TestTileChanged(t *testing.T) {
	h := New()
	sub, cancel := h.Subscribe("a")
	defer cancel()
	for _, m := range []string{"traps", "checks", "traps"} {
		h.TileChanged("a", m)
	}
	h.TileChanged("b", "other")
	<-sub.C
	if got, _ := sub.Take(); !slices.Equal(got, []string{"checks", "traps"}) {
		t.Errorf("changed tiles = %v", got)
	}
	if got, _ := sub.Take(); len(got) != 0 {
		t.Errorf("tiles given twice: %v", got)
	}
}

func TestSend(t *testing.T) {
	h := New()
	sub, cancel := h.Subscribe("a")
	defer cancel()
	h.Send("a", Message{"checks", json.RawMessage("1")})
	h.Send("a", Message{"checks", json.RawMessage("2")})
	h.Send("b", Message{"checks", json.RawMessage("3")})
	<-sub.C
	if tiles, got := sub.Take(); len(tiles) != 0 || len(got) != 2 || string(got[1].Data) != "2" {
		t.Errorf("tiles %v, messages %v", tiles, got)
	}

	h.Send("a", Message{"other", json.RawMessage("0")})
	for range maxMessages {
		h.Send("a", Message{"checks", json.RawMessage("1")})
	}
	tiles, got := sub.Take()
	if !slices.Equal(tiles, []string{"checks"}) || len(got) != 2 || got[0].Module != "other" {
		t.Errorf("a full queue gave tiles %v and %d messages", tiles, len(got))
	}
}
