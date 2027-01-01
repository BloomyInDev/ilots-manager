package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

var (
	ErrNotFound = errors.New("not found")
	ErrIDTaken  = errors.New("room id already taken")
)

const selectRooms = `SELECT *, (SELECT COUNT(*) > 0 AND COUNT(COALESCE(goal_at, released_at)) = COUNT(*)
	FROM slots WHERE room_id = rooms.id AND type = 'player') AS ended FROM rooms`

type roomRow struct {
	models.Room
	CreatedAtUnix int64 `db:"created_at"`
}

func (r roomRow) model() models.Room {
	room := r.Room
	room.CreatedAt = time.Unix(r.CreatedAtUnix, 0)
	return room
}

func (db *DB) CreateRoom(room models.Room, slots []models.Slot) (err error) {
	tx, err := db.write.Beginx()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	_, err = tx.Exec(`INSERT INTO rooms (id, name, password, server_password, seed_name, ap_version, owner_id,
		created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		room.ID, room.Name, room.Password, room.ServerPassword, room.SeedName, room.APVersion, room.OwnerID,
		room.CreatedAt.Unix())
	if sqliteCode(err) == sqliteConstraintPrimaryKey {
		return ErrIDTaken
	}
	if err != nil {
		return fmt.Errorf("insert room: %w", err)
	}

	for _, s := range slots {
		if _, err = tx.Exec(`INSERT INTO slots (room_id, slot, name, game, type) VALUES (?, ?, ?, ?, ?)`,
			room.ID, s.Slot, s.Name, s.Game, s.Type); err != nil {
			return fmt.Errorf("insert slot %d: %w", s.Slot, err)
		}
	}
	return tx.Commit()
}

func (db *DB) Room(id string) (models.Room, error) {
	var row roomRow
	err := db.read.Get(&row, selectRooms+` WHERE id = ?`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Room{}, ErrNotFound
	}
	if err != nil {
		return models.Room{}, err
	}
	return row.model(), nil
}

func (db *DB) Rooms() ([]models.Room, error) {
	return db.rooms(selectRooms + ` ORDER BY created_at DESC`)
}

func (db *DB) RoomsOwnedBy(userID int64) ([]models.Room, error) {
	return db.rooms(selectRooms+` WHERE owner_id = ? ORDER BY created_at DESC`, userID)
}

func (db *DB) rooms(query string, args ...any) ([]models.Room, error) {
	var rows []roomRow
	if err := db.read.Select(&rows, query, args...); err != nil {
		return nil, err
	}
	rooms := make([]models.Room, len(rows))
	for i, r := range rows {
		rooms[i] = r.model()
	}
	return rooms, nil
}

func (db *DB) Slots(roomID string) ([]models.Slot, error) {
	var slots []models.Slot
	err := db.read.Select(&slots, `SELECT slot, name, game, type, goal_at IS NOT NULL AS goal,
		released_at IS NOT NULL AS released FROM slots WHERE room_id = ? ORDER BY slot`, roomID)
	return slots, err
}

// MarkGoal keeps the first time it is called with for a slot.
func (db *DB) MarkGoal(roomID string, slot int, at time.Time) error {
	_, err := db.write.Exec(`UPDATE slots SET goal_at = ? WHERE room_id = ? AND slot = ? AND goal_at IS NULL`,
		at.UnixMilli(), roomID, slot)
	return err
}

// MarkReleased keeps the first time it is called with for a slot.
func (db *DB) MarkReleased(roomID string, slot int, at time.Time) error {
	_, err := db.write.Exec(`UPDATE slots SET released_at = ? WHERE room_id = ? AND slot = ? AND released_at IS NULL`,
		at.UnixMilli(), roomID, slot)
	return err
}

func (db *DB) RenameRoom(id, name string) error {
	_, err := db.write.Exec(`UPDATE rooms SET name = ? WHERE id = ?`, name, id)
	return err
}

func (db *DB) SetRoomPassword(id, password string) error {
	_, err := db.write.Exec(`UPDATE rooms SET password = ? WHERE id = ?`, password, id)
	return err
}

func (db *DB) DeleteRoom(id string) error {
	res, err := db.write.Exec(`DELETE FROM rooms WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PlayerCounts is each room's number of player slots, groups and spectators left out.
func (db *DB) PlayerCounts() (map[string]int, error) {
	var rows []struct {
		RoomID string `db:"room_id"`
		N      int    `db:"n"`
	}
	if err := db.read.Select(&rows, `SELECT room_id, COUNT(*) AS n FROM slots WHERE type = 'player' GROUP BY room_id`); err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.RoomID] = r.N
	}
	return out, nil
}
