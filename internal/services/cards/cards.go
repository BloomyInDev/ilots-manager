// Package cards decides which boxes a room page shows, and in what order.
package cards

import (
	"errors"
	"slices"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/modules"
)

const (
	Players  = "players"
	Activity = "activity"
)

var ErrNoSuchCard = errors.New("no such card")

// ModuleCard is the ID of a module's card, prefixed so no file name can clash with ours.
func ModuleCard(moduleID string) string { return "module:" + moduleID }

type Card struct {
	models.RoomCard
	// Module is nil for our own cards.
	Module *modules.Module
}

func (c Card) Name() string {
	switch {
	case c.Module != nil:
		return c.Module.Name
	case c.ID == Players:
		return "Players"
	}
	return "Activity"
}

type Service struct {
	DB      *db.DB
	Modules *modules.Host
}

// Room lists every card the room can show, hidden ones included, in display order.
func (s *Service) Room(roomID string) ([]Card, error) {
	saved, err := s.DB.RoomCards(roomID)
	if err != nil {
		return nil, err
	}
	enabled, err := s.Modules.Enabled(roomID)
	if err != nil {
		return nil, err
	}
	available := []Card{{RoomCard: models.RoomCard{ID: Players}}, {RoomCard: models.RoomCard{ID: Activity}}}
	for _, m := range enabled {
		if m.Panel {
			available = append(available, Card{RoomCard: models.RoomCard{ID: ModuleCard(m.ID)}, Module: m})
		}
	}
	return arrange(available, saved), nil
}

// arrange follows the saved order; cards it doesn't know come last, and saved ones no longer
// available are dropped.
func arrange(available []Card, saved []models.RoomCard) []Card {
	var out, rest []Card
	for _, s := range saved {
		if i := indexOf(available, s.ID); i >= 0 {
			c := available[i]
			c.Hidden = s.Hidden
			out = append(out, c)
		}
	}
	for _, c := range available {
		if indexOf(out, c.ID) < 0 {
			rest = append(rest, c)
		}
	}
	return append(out, rest...)
}

func indexOf(cards []Card, id string) int {
	return slices.IndexFunc(cards, func(c Card) bool { return c.ID == id })
}

// Move shifts a card one place, by -1 or 1; past either end it stays put.
func (s *Service) Move(roomID, id string, by int) error {
	return s.change(roomID, id, func(list []Card, i int) {
		if to := i + by; to >= 0 && to < len(list) {
			list[i], list[to] = list[to], list[i]
		}
	})
}

func (s *Service) SetHidden(roomID, id string, hidden bool) error {
	return s.change(roomID, id, func(list []Card, i int) { list[i].Hidden = hidden })
}

func (s *Service) change(roomID, id string, edit func(list []Card, i int)) error {
	list, err := s.Room(roomID)
	if err != nil {
		return err
	}
	i := indexOf(list, id)
	if i < 0 {
		return ErrNoSuchCard
	}
	edit(list, i)
	save := make([]models.RoomCard, len(list))
	for i, c := range list {
		save[i] = c.RoomCard
	}
	return s.DB.SetRoomCards(roomID, save)
}
