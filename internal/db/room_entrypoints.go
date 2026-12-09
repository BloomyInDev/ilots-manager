package db

import "slices"

// RoomEntrypoints holds the room's explicit choices; entry points it never chose are absent.
func (db *DB) RoomEntrypoints(roomID string) (map[string]bool, error) {
	var rows []struct {
		Entrypoint string `db:"entrypoint"`
		Enabled    bool   `db:"enabled"`
	}
	if err := db.read.Select(&rows, `SELECT entrypoint, enabled FROM room_entrypoints WHERE room_id = ?`,
		roomID); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.Entrypoint] = r.Enabled
	}
	return out, nil
}

func (db *DB) SetRoomEntrypoint(roomID, entrypoint string, enabled bool) error {
	_, err := db.write.Exec(`INSERT INTO room_entrypoints (room_id, entrypoint, enabled) VALUES (?, ?, ?)
		ON CONFLICT (room_id, entrypoint) DO UPDATE SET enabled = excluded.enabled`, roomID, entrypoint, enabled)
	return err
}

// DropLeases forgets the room's addresses in an entry point, even permanent ones.
func (db *DB) DropLeases(roomID, entrypoint string) error {
	_, err := db.write.Exec(`DELETE FROM leases WHERE room_id = ? AND entrypoint = ?`, roomID, entrypoint)
	return err
}

func (db *DB) pruneRoomEntrypoints(keep []string) error {
	var eps []string
	if err := db.read.Select(&eps, `SELECT DISTINCT entrypoint FROM room_entrypoints`); err != nil {
		return err
	}
	for _, ep := range eps {
		if !slices.Contains(keep, ep) {
			if _, err := db.write.Exec(`DELETE FROM room_entrypoints WHERE entrypoint = ?`, ep); err != nil {
				return err
			}
		}
	}
	return nil
}
