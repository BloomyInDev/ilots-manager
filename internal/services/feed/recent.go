package feed

import (
	"context"
	"fmt"
	"log/slog"
)

type RoomLine struct {
	RoomID string
	Line
}

// Recent is the newest events of every room, newest first.
func (s *Service) Recent(ctx context.Context, limit int) ([]RoomLine, error) {
	events, err := s.DB.RecentEvents(limit)
	if err != nil {
		return nil, err
	}
	byRoom := map[string]names{}
	out := make([]RoomLine, len(events))
	for i, ev := range events {
		n, ok := byRoom[ev.RoomID]
		if !ok {
			if n, err = s.Tracker.Names(ctx, ev.RoomID); err != nil {
				slog.Warn("feed names", "room", ev.RoomID, "err", err)
				n = bareNames{}
			}
			byRoom[ev.RoomID] = n
		}
		out[i] = RoomLine{RoomID: ev.RoomID, Line: render(ev, n)}
	}
	return out, nil
}

// bareNames stands in when a room's data can't be read, so one broken room keeps the feed up.
type bareNames struct{}

func (bareNames) Player(slot int) string          { return fmt.Sprintf("Player %d", slot) }
func (bareNames) Item(_ int, id int64) string     { return fmt.Sprintf("Item %d", id) }
func (bareNames) Location(_ int, id int64) string { return fmt.Sprintf("Location %d", id) }
