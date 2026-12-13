package cards

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/modules"
)

// layout writes the cards as "players activity(hidden) ...".
func layout(cards []Card) string {
	var out []string
	for _, c := range cards {
		if c.Hidden {
			c.ID += "(hidden)"
		}
		out = append(out, c.ID)
	}
	return strings.Join(out, " ")
}

func TestArrange(t *testing.T) {
	available := []Card{{RoomCard: models.RoomCard{ID: "players"}}, {RoomCard: models.RoomCard{ID: "activity"}},
		{RoomCard: models.RoomCard{ID: "module:traps"}}}
	for name, tc := range map[string]struct {
		saved []models.RoomCard
		want  string
	}{
		"never arranged": {nil, "players activity module:traps"},
		"new card last":  {[]models.RoomCard{{ID: "activity"}, {ID: "players", Hidden: true}}, "activity players(hidden) module:traps"},
		"module now off": {[]models.RoomCard{{ID: "module:gone"}, {ID: "module:traps"}}, "module:traps players activity"},
	} {
		if got := layout(arrange(available, tc.saved)); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

func TestMoveAndHide(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.CreateRoom(models.Room{ID: "abc", Name: "Room"}, nil); err != nil {
		t.Fatal(err)
	}
	s := &Service{DB: database, Modules: &modules.Host{DB: database}}

	for _, step := range []struct {
		do   func() error
		want string
	}{
		{func() error { return s.Move("abc", Activity, -1) }, "activity players"},
		{func() error { return s.Move("abc", Activity, -1) }, "activity players"},
		{func() error { return s.SetHidden("abc", Activity, true) }, "activity(hidden) players"},
		{func() error { return s.Move("abc", Activity, 1) }, "players activity(hidden)"},
		{func() error { return s.SetHidden("abc", Activity, false) }, "players activity"},
	} {
		if err := step.do(); err != nil {
			t.Fatal(err)
		}
		list, err := s.Room("abc")
		if err != nil {
			t.Fatal(err)
		}
		if got := layout(list); got != step.want {
			t.Errorf("cards = %s, want %s", got, step.want)
		}
	}
	if err := s.SetHidden("abc", "module:nope", true); !errors.Is(err, ErrNoSuchCard) {
		t.Errorf("unknown card: err = %v, want ErrNoSuchCard", err)
	}
}
