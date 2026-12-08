package live

import "testing"

func TestNotifyCoalesces(t *testing.T) {
	h := New()
	ch, cancel := h.Subscribe("a")
	other, cancelOther := h.Subscribe("b")
	defer cancelOther()
	h.Notify("a")
	h.Notify("a")
	<-ch
	select {
	case <-ch:
		t.Error("two notifications before a read gave two signals")
	default:
	}
	select {
	case <-other:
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
