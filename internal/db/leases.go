package db

import (
	"database/sql"
	"errors"
	"slices"
	"time"
)

type Lease struct {
	Entrypoint string `db:"entrypoint"`
	Slot       string `db:"slot"`
	RoomID     string `db:"room_id"`
	Active     bool   `db:"active"`
	// LastUsed is Unix seconds; only Leases fills it.
	LastUsed int64 `db:"last_used"`
}

// AcquireLease gives the room an address of the entry point, in this order: the one it held
// last, one never used, then the free one idle the longest. ok is false when every slot is taken.
func (db *DB) AcquireLease(entrypoint string, slots []string, roomID string) (slot string, ok bool, err error) {
	tx, err := db.write.Beginx()
	if err != nil {
		return "", false, err
	}
	defer func() {
		if err != nil || !ok {
			_ = tx.Rollback()
		}
	}()
	now := time.Now().Unix()

	err = tx.Get(&slot, `SELECT slot FROM leases WHERE entrypoint = ? AND room_id = ?`, entrypoint, roomID)
	if err == nil {
		if _, err = tx.Exec(`UPDATE leases SET active = 1, last_used = ? WHERE entrypoint = ? AND slot = ?`,
			now, entrypoint, slot); err != nil {
			return "", false, err
		}
		return slot, true, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}

	var used []string
	if err = tx.Select(&used, `SELECT slot FROM leases WHERE entrypoint = ?`, entrypoint); err != nil {
		return "", false, err
	}
	for _, s := range slots {
		if !slices.Contains(used, s) {
			if _, err = tx.Exec(`INSERT INTO leases (entrypoint, slot, room_id, active, last_used) VALUES (?, ?, ?, 1, ?)`,
				entrypoint, s, roomID, now); err != nil {
				return "", false, err
			}
			return s, true, tx.Commit()
		}
	}

	err = tx.Get(&slot, `SELECT slot FROM leases WHERE entrypoint = ? AND active = 0 ORDER BY last_used LIMIT 1`,
		entrypoint)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if _, err = tx.Exec(`UPDATE leases SET room_id = ?, active = 1, last_used = ? WHERE entrypoint = ? AND slot = ?`,
		roomID, now, entrypoint, slot); err != nil {
		return "", false, err
	}
	return slot, true, tx.Commit()
}

// ReleaseLeases frees the room's addresses in these entry points, keeping them as its last ones.
func (db *DB) ReleaseLeases(roomID string, entrypoints []string) error {
	for _, ep := range entrypoints {
		if _, err := db.write.Exec(`UPDATE leases SET active = 0, last_used = ? WHERE room_id = ? AND entrypoint = ?`,
			time.Now().Unix(), roomID, ep); err != nil {
			return err
		}
	}
	return nil
}

// ReleaseAll frees every address of these entry points, for a start where no room runs yet.
func (db *DB) ReleaseAll(entrypoints []string) error {
	for _, ep := range entrypoints {
		if _, err := db.write.Exec(`UPDATE leases SET active = 0 WHERE entrypoint = ?`, ep); err != nil {
			return err
		}
	}
	return nil
}

// PruneLeases drops leases of an entry point that no longer lists their slot.
func (db *DB) PruneLeases(entrypoint string, slots []string) error {
	var held []string
	if err := db.read.Select(&held, `SELECT slot FROM leases WHERE entrypoint = ?`, entrypoint); err != nil {
		return err
	}
	for _, s := range held {
		if !slices.Contains(slots, s) {
			if _, err := db.write.Exec(`DELETE FROM leases WHERE entrypoint = ? AND slot = ?`, entrypoint, s); err != nil {
				return err
			}
		}
	}
	return nil
}

// PruneEntrypoints drops leases and room choices of entry points no longer configured.
func (db *DB) PruneEntrypoints(keep []string) error {
	if err := db.pruneRoomEntrypoints(keep); err != nil {
		return err
	}
	var eps []string
	if err := db.read.Select(&eps, `SELECT DISTINCT entrypoint FROM leases`); err != nil {
		return err
	}
	for _, ep := range eps {
		if !slices.Contains(keep, ep) {
			if _, err := db.write.Exec(`DELETE FROM leases WHERE entrypoint = ?`, ep); err != nil {
				return err
			}
		}
	}
	return nil
}

// Lease returns ErrNotFound for a slot no room ever held.
func (db *DB) Lease(entrypoint, slot string) (Lease, error) {
	var l Lease
	err := db.read.Get(&l, `SELECT entrypoint, slot, room_id, active FROM leases WHERE entrypoint = ? AND slot = ?`,
		entrypoint, slot)
	if errors.Is(err, sql.ErrNoRows) {
		return l, ErrNotFound
	}
	return l, err
}

func (db *DB) ActiveLeases(roomID string) ([]Lease, error) {
	var ls []Lease
	err := db.read.Select(&ls, `SELECT entrypoint, slot, room_id, active FROM leases WHERE room_id = ? AND active = 1
		ORDER BY entrypoint`, roomID)
	return ls, err
}

// Leases lists every slot of the entry point some room holds or held last.
func (db *DB) Leases(entrypoint string) ([]Lease, error) {
	var ls []Lease
	err := db.read.Select(&ls, `SELECT entrypoint, slot, room_id, active, last_used FROM leases WHERE entrypoint = ?`,
		entrypoint)
	return ls, err
}
