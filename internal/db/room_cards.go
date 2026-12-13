package db

import "github.com/bloomyindev/ilots-manager/internal/models"

// RoomCards is the room's saved arrangement in order, empty when nobody arranged it.
func (db *DB) RoomCards(roomID string) ([]models.RoomCard, error) {
	var cards []models.RoomCard
	err := db.read.Select(&cards, `SELECT card, hidden FROM room_cards WHERE room_id = ? ORDER BY position`, roomID)
	return cards, err
}

func (db *DB) SetRoomCards(roomID string, cards []models.RoomCard) (err error) {
	tx, err := db.write.Beginx()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.Exec(`DELETE FROM room_cards WHERE room_id = ?`, roomID); err != nil {
		return err
	}
	for i, c := range cards {
		if _, err = tx.Exec(`INSERT INTO room_cards (room_id, card, position, hidden) VALUES (?, ?, ?, ?)`,
			roomID, c.ID, i, c.Hidden); err != nil {
			return err
		}
	}
	return tx.Commit()
}
