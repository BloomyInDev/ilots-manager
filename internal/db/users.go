package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

var (
	ErrUsernameTaken = errors.New("username already taken")
	ErrUserOwnsRooms = errors.New("the user still owns rooms")
)

type userRow struct {
	ID            int64          `db:"id"`
	Username      string         `db:"username"`
	OIDCSub       sql.NullString `db:"oidc_sub"`
	PasswordHash  string         `db:"password_hash"`
	Admin         bool           `db:"admin"`
	CreatedAtUnix int64          `db:"created_at"`
	LastLoginUnix sql.NullInt64  `db:"last_login"`
}

func (r userRow) model() models.User {
	u := models.User{ID: r.ID, Username: r.Username, OIDCSub: r.OIDCSub.String, PasswordHash: r.PasswordHash,
		Admin: r.Admin, CreatedAt: time.Unix(r.CreatedAtUnix, 0)}
	if r.LastLoginUnix.Valid {
		u.LastLogin = time.Unix(r.LastLoginUnix.Int64, 0)
	}
	return u
}

// CreateUser hands the rooms made before accounts existed to the first account created.
func (db *DB) CreateUser(u models.User) (_ models.User, err error) {
	tx, err := db.write.Beginx()
	if err != nil {
		return u, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	var count int
	if err = tx.Get(&count, `SELECT COUNT(*) FROM users`); err != nil {
		return u, err
	}
	sub := sql.NullString{String: u.OIDCSub, Valid: u.OIDCSub != ""}
	res, err := tx.Exec(`INSERT INTO users (username, oidc_sub, password_hash, admin, created_at) VALUES (?, ?, ?, ?, ?)`,
		u.Username, sub, u.PasswordHash, u.Admin, u.CreatedAt.Unix())
	if sqliteCode(err) == sqliteConstraintUnique {
		return u, ErrUsernameTaken
	}
	if err != nil {
		return u, fmt.Errorf("insert user: %w", err)
	}
	if u.ID, err = res.LastInsertId(); err != nil {
		return u, err
	}
	if count == 0 {
		if _, err = tx.Exec(`UPDATE rooms SET owner_id = ? WHERE owner_id IS NULL`, u.ID); err != nil {
			return u, err
		}
	}
	return u, tx.Commit()
}

func (db *DB) user(query string, arg any) (models.User, error) {
	var row userRow
	err := db.read.Get(&row, `SELECT * FROM users WHERE `+query, arg)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	return row.model(), err
}

func (db *DB) UserByID(id int64) (models.User, error) { return db.user(`id = ?`, id) }

func (db *DB) UserByName(name string) (models.User, error) { return db.user(`username = ?`, name) }

func (db *DB) UserByOIDCSub(sub string) (models.User, error) { return db.user(`oidc_sub = ?`, sub) }

func (db *DB) Users() ([]models.User, error) {
	var rows []userRow
	if err := db.read.Select(&rows, `SELECT * FROM users ORDER BY username`); err != nil {
		return nil, err
	}
	users := make([]models.User, len(rows))
	for i, r := range rows {
		users[i] = r.model()
	}
	return users, nil
}

func (db *DB) updateUser(name, set string, arg any) error {
	res, err := db.write.Exec(`UPDATE users SET `+set+` = ? WHERE username = ?`, arg, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (db *DB) SetPassword(name, hash string) error { return db.updateUser(name, "password_hash", hash) }

func (db *DB) SetAdmin(name string, admin bool) error { return db.updateUser(name, "admin", admin) }

// DeleteUser refuses while the user owns rooms; their sessions go with them.
func (db *DB) DeleteUser(name string) error {
	u, err := db.UserByName(name)
	if err != nil {
		return err
	}
	var owned int
	if err := db.read.Get(&owned, `SELECT COUNT(*) FROM rooms WHERE owner_id = ?`, u.ID); err != nil {
		return err
	}
	if owned > 0 {
		return ErrUserOwnsRooms
	}
	_, err = db.write.Exec(`DELETE FROM users WHERE id = ?`, u.ID)
	return err
}

func (db *DB) CreateSession(tokenHash string, userID int64, expires time.Time) error {
	_, err := db.write.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expires.Unix())
	return err
}

func (db *DB) SetLastLogin(userID int64, at time.Time) error {
	_, err := db.write.Exec(`UPDATE users SET last_login = ? WHERE id = ?`, at.Unix(), userID)
	return err
}

// ActiveSessions counts each user's unexpired sessions.
func (db *DB) ActiveSessions() (map[int64]int, error) {
	var rows []struct {
		UserID int64 `db:"user_id"`
		N      int   `db:"n"`
	}
	if err := db.read.Select(&rows, `SELECT user_id, COUNT(*) AS n FROM sessions WHERE expires_at > ? GROUP BY user_id`,
		time.Now().Unix()); err != nil {
		return nil, err
	}
	out := make(map[int64]int, len(rows))
	for _, r := range rows {
		out[r.UserID] = r.N
	}
	return out, nil
}

// SessionUser returns ErrNotFound for an unknown or expired session.
func (db *DB) SessionUser(tokenHash string) (models.User, error) {
	var row userRow
	err := db.read.Get(&row, `SELECT users.* FROM sessions JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = ? AND sessions.expires_at > ?`, tokenHash, time.Now().Unix())
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	return row.model(), err
}

// DeleteOtherSessions ends every session of the user but the one with this hash.
func (db *DB) DeleteOtherSessions(userID int64, keepHash string) error {
	_, err := db.write.Exec(`DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, keepHash)
	return err
}

func (db *DB) DeleteSession(tokenHash string) error {
	_, err := db.write.Exec(`DELETE FROM sessions WHERE token_hash = ? OR expires_at <= ?`, tokenHash, time.Now().Unix())
	return err
}
