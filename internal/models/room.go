package models

import "time"

type Room struct {
	ID             string `db:"id"`
	Name           string `db:"name"`
	Password       string `db:"password"`
	ServerPassword string `db:"server_password"`
	SeedName       string `db:"seed_name"`
	APVersion      string `db:"ap_version"`
	// OwnerID is nil for a room made before accounts existed and not yet claimed.
	OwnerID   *int64    `db:"owner_id"`
	CreatedAt time.Time `db:"-"`
	// Ended is computed: every player reached their goal or was released.
	Ended bool `db:"ended"`
}

type Slot struct {
	Slot int    `db:"slot"`
	Name string `db:"name"`
	Game string `db:"game"`
	Type string `db:"type"`
	// Goal and Released are as last seen, so they hold while the room sleeps.
	Goal     bool `db:"goal"`
	Released bool `db:"released"`
}

// RoomCard is one box of the room page: "players", "activity" or "module:<id>".
type RoomCard struct {
	ID     string `db:"card"`
	Hidden bool   `db:"hidden"`
}

// Event is one packet the observer recorded; Payload is its JSON as the room sent it.
type Event struct {
	ID      int64
	RoomID  string
	Time    time.Time
	Type    string
	Payload []byte
}

type User struct {
	ID       int64  `db:"id"`
	Username string `db:"username"`
	// OIDCSub is empty for a local account.
	OIDCSub      string    `db:"oidc_sub"`
	PasswordHash string    `db:"password_hash"`
	Admin        bool      `db:"admin"`
	CreatedAt    time.Time `db:"-"`
	// LastLogin is zero for an account that has not logged in since it was recorded.
	LastLogin time.Time `db:"-"`
}
