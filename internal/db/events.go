package db

import (
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

func (db *DB) AddEvent(ev models.Event) (int64, error) {
	res, err := db.write.Exec(`INSERT INTO events (room_id, ts, type, payload) VALUES (?, ?, ?, ?)`,
		ev.RoomID, ev.Time.UnixMilli(), ev.Type, string(ev.Payload))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Events returns a room's newest events after afterID, at most limit of them, oldest first.
func (db *DB) Events(roomID string, afterID int64, limit int) ([]models.Event, error) {
	return db.events(`SELECT id, ts, type, payload FROM (
			SELECT id, ts, type, payload FROM events WHERE room_id = ? AND id > ? ORDER BY id DESC LIMIT ?
		) ORDER BY id`, roomID, afterID, limit)
}

func (db *DB) events(query, roomID string, args ...any) ([]models.Event, error) {
	var rows []struct {
		ID      int64  `db:"id"`
		TS      int64  `db:"ts"`
		Type    string `db:"type"`
		Payload string `db:"payload"`
	}
	err := db.read.Select(&rows, query, append([]any{roomID}, args...)...)
	if err != nil {
		return nil, err
	}
	events := make([]models.Event, len(rows))
	for i, r := range rows {
		events[i] = models.Event{ID: r.ID, RoomID: roomID, Time: time.UnixMilli(r.TS), Type: r.Type,
			Payload: []byte(r.Payload)}
	}
	return events, nil
}

// EventsFrom pages through a room's log from the oldest: up to limit events after afterID.
func (db *DB) EventsFrom(roomID string, afterID int64, limit int) ([]models.Event, error) {
	return db.events(`SELECT id, ts, type, payload FROM events WHERE room_id = ? AND id > ? ORDER BY id LIMIT ?`,
		roomID, afterID, limit)
}
