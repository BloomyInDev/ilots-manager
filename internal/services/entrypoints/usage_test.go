package entrypoints

import (
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

func TestUsage(t *testing.T) {
	pool := config.Entrypoint{Type: config.PortPool, Name: "pool", Label: "Pool", Default: true, PublicHost: "vps.test",
		Ports: []int{41000, 41001, 41002}, PublicPorts: []int{51000, 51001, 51002}, Lease: config.LeaseWake, TLS: true}
	s := choicesService(t, domain, pool)
	if err := s.Set("def", "domain", false, false); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"abc", "def"} {
		if err := s.Acquire(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Release("abc"); err != nil {
		t.Fatal(err)
	}

	usage, err := s.Usage([]string{"abc", "def"})
	if err != nil {
		t.Fatal(err)
	}
	if usage[0].Rooms != 1 || usage[0].Held != nil {
		t.Errorf("domain = %+v, want 1 room and no slots", usage[0])
	}
	u := usage[1]
	if u.Rooms != 2 || u.Free != 2 || len(u.Held) != 2 {
		t.Fatalf("pool = %+v, want 2 rooms, 2 free, 2 held", u)
	}
	if h := u.Held[0]; h.Slot != "41000" || h.Address != "wss://vps.test:51000" || h.RoomID != "abc" || h.Active {
		t.Errorf("first slot = %+v, want abc's, released", h)
	}
	if h := u.Held[1]; h.RoomID != "def" || !h.Active {
		t.Errorf("second slot = %+v, want def's, held", h)
	}
}
