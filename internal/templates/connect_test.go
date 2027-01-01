package templates

import (
	"context"
	"strings"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
	"github.com/bloomyindev/ilots-manager/internal/services/rooms"
)

func TestConnectFollowsTheRoomState(t *testing.T) {
	addr := entrypoints.Address{Label: "Hostname", Value: "wss://abc.ap.test:443", Encrypted: true}
	cases := []struct {
		name        string
		view        ConnectView
		want, avoid []string
	}{
		{"asleep", ConnectView{RoomID: "abc", State: rooms.Asleep},
			[]string{`action="/rooms/abc/wake"`, "Start room"}, []string{"could not start", "wss://"}},
		{"failed", ConnectView{RoomID: "abc", State: rooms.Asleep, WakeFailed: true},
			[]string{"could not start", "Start room"}, nil},
		{"starting", ConnectView{RoomID: "abc", State: rooms.Starting},
			[]string{"Starting"}, []string{"Start room", "wss://"}},
		{"running", ConnectView{RoomID: "abc", State: rooms.Running, Addresses: []entrypoints.Address{addr}, Password: true},
			[]string{"wss://abc.ap.test:443", "room password"}, []string{"Start room", "Stop room"}},
		{"running, can stop", ConnectView{RoomID: "abc", State: rooms.Running, CanStop: true},
			[]string{`action="/rooms/abc/stop"`, "Stop room"}, nil},
		{"running, no address", ConnectView{RoomID: "abc", State: rooms.Running},
			[]string{"Every game address is taken"}, nil},
	}
	for _, c := range cases {
		var b strings.Builder
		if err := Connect(c.view).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		for _, w := range c.want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q in %s", c.name, w, b.String())
			}
		}
		for _, a := range c.avoid {
			if strings.Contains(b.String(), a) {
				t.Errorf("%s: unexpected %q in %s", c.name, a, b.String())
			}
		}
	}
}
