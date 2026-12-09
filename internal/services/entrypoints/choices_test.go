package entrypoints

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

func choicesService(t *testing.T, list ...config.Entrypoint) *Service {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	for _, id := range []string{"abc", "def"} {
		if err := database.CreateRoom(models.Room{ID: id, Name: id, ServerPassword: "admin", SeedName: "1",
			APVersion: "0.6.8", CreatedAt: time.Now()}, nil); err != nil {
			t.Fatal(err)
		}
	}
	return &Service{DB: database, List: list}
}

var (
	domain = config.Entrypoint{Type: config.Domain, Name: "domain", Label: "Hostname", Default: true,
		Host: "{room}.ap.test", PublicPort: 443}
	vps = config.Entrypoint{Type: config.PortPool, Name: "vps", Label: "VPS", PublicHost: "vps.test",
		Ports: []int{41000}, Lease: config.LeasePermanent}
)

func addresses(t *testing.T, s *Service, roomID string) string {
	t.Helper()
	addrs, err := s.Addresses(roomID)
	if err != nil {
		t.Fatal(err)
	}
	var vals []string
	for _, a := range addrs {
		vals = append(vals, a.Value)
	}
	return strings.Join(vals, " ")
}

func TestRoomsFollowDefaultsUntilTheyChoose(t *testing.T) {
	s := choicesService(t, domain, vps)

	if err := s.Acquire("abc"); err != nil {
		t.Fatal(err)
	}
	if got := addresses(t, s, "abc"); got != "abc.ap.test:443" {
		t.Errorf("never chose: %q, want the default domain only", got)
	}
	if on, _ := s.Allows("vps", "abc"); on {
		t.Error("vps allowed without being chosen")
	}

	if err := s.Set("abc", "vps", true, true); err != nil {
		t.Fatal(err)
	}
	if got := addresses(t, s, "abc"); got != "abc.ap.test:443 vps.test:41000" {
		t.Errorf("vps turned on while running: %q", got)
	}
	if addrs, _ := s.Addresses("abc"); addrs[1].Label != "VPS" || addrs[1].Encrypted {
		t.Errorf("vps address = %+v, want its label and not encrypted", addrs[1])
	}

	if err := s.Set("abc", "vps", false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Lease("vps", "41000"); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("permanent lease kept after turning vps off: err = %v", err)
	}
	if err := s.Acquire("def"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("def", "domain", false, false); err != nil {
		t.Fatal(err)
	}
	if got := addresses(t, s, "def"); got != "" {
		t.Errorf("def turned everything off: %q", got)
	}

	if err := s.Set("abc", "tunnel", true, false); !errors.Is(err, ErrNoSuchEntrypoint) {
		t.Errorf("unknown entry point: err = %v", err)
	}
}

func TestChooseAtCreation(t *testing.T) {
	s := choicesService(t, domain, vps)
	if err := s.Choose("abc", map[string]bool{"vps": true, "tunnel": true}); err != nil {
		t.Fatal(err)
	}
	on, err := s.Enabled("abc")
	if err != nil {
		t.Fatal(err)
	}
	if on["domain"] || !on["vps"] || len(on) != 2 {
		t.Errorf("enabled = %v, want vps only", on)
	}
}

func TestLoneEntrypointIsAlwaysOn(t *testing.T) {
	off := vps
	s := choicesService(t, off)
	if err := s.DB.SetRoomEntrypoint("abc", "vps", false); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.Allows("vps", "abc"); !on {
		t.Error("the only entry point is off")
	}
}

func TestPruneDropsChoicesOfRemovedEntrypoints(t *testing.T) {
	s := choicesService(t, domain, vps)
	if err := s.Set("abc", "vps", true, false); err != nil {
		t.Fatal(err)
	}
	s.List = []config.Entrypoint{domain}
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	chosen, err := s.DB.RoomEntrypoints("abc")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := chosen["vps"]; ok {
		t.Errorf("choice of a removed entry point kept: %v", chosen)
	}
}
