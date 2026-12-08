package entrypoints

import (
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

func TestRoomForHost(t *testing.T) {
	e := config.Entrypoint{Type: config.Domain, Host: "{room}.ap.example.org"}
	for host, want := range map[string]string{
		"abcd2345.ap.example.org":      "abcd2345",
		"ABCD2345.ap.example.org.:443": "abcd2345",
		"ap.example.org":               "",
		".ap.example.org":              "",
		"x.y.ap.example.org":           "",
		"abcd2345.ap.example.com":      "",
	} {
		got, ok := RoomForHost(e, host)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", host, got, ok, want)
		}
	}
}
