package db

import (
	"database/sql"
	"errors"
)

func (db *DB) EnabledModules(roomID string) ([]string, error) {
	var mods []string
	err := db.read.Select(&mods, `SELECT module FROM room_modules WHERE room_id = ? ORDER BY module`, roomID)
	return mods, err
}

func (db *DB) EnableModule(roomID, module string) error {
	_, err := db.write.Exec(`INSERT OR IGNORE INTO room_modules (room_id, module) VALUES (?, ?)`, roomID, module)
	return err
}

func (db *DB) DisableModule(roomID, module string) error {
	_, err := db.write.Exec(`DELETE FROM room_modules WHERE room_id = ? AND module = ?`, roomID, module)
	return err
}

// KVGet returns nil for a key never set.
func (db *DB) KVGet(module, roomID, key string) ([]byte, error) {
	var v []byte
	err := db.read.Get(&v, `SELECT value FROM module_kv WHERE module = ? AND room_id = ? AND key = ?`,
		module, roomID, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (db *DB) KVSet(module, roomID, key string, value []byte) error {
	_, err := db.write.Exec(`INSERT INTO module_kv (module, room_id, key, value) VALUES (?, ?, ?, ?)
		ON CONFLICT (module, room_id, key) DO UPDATE SET value = excluded.value`, module, roomID, key, value)
	return err
}

func (db *DB) KVClear(module, roomID string) error {
	_, err := db.write.Exec(`DELETE FROM module_kv WHERE module = ? AND room_id = ?`, module, roomID)
	return err
}
