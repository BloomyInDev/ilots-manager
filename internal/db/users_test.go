package db

import (
	"errors"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

func TestFirstUserTakesOrphanRooms(t *testing.T) {
	database := openTest(t)
	if err := database.CreateRoom(testRoom("old"), nil); err != nil {
		t.Fatal(err)
	}
	alice, err := database.CreateUser(models.User{Username: "alice", Admin: true, CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := database.CreateUser(models.User{Username: "bob", OIDCSub: "sub-bob", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	room, _ := database.Room("old")
	if room.OwnerID == nil || *room.OwnerID != alice.ID {
		t.Errorf("orphan room owner = %v, want %d", room.OwnerID, alice.ID)
	}
	if _, err := database.CreateUser(models.User{Username: "ALICE", CreatedAt: time.Now()}); !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("same name, other case: err = %v", err)
	}
	if got, err := database.UserByOIDCSub("sub-bob"); err != nil || got.ID != bob.ID {
		t.Errorf("by sub = %+v, %v", got, err)
	}
	if err := database.DeleteUser("alice"); !errors.Is(err, ErrUserOwnsRooms) {
		t.Errorf("delete an owner: err = %v", err)
	}
}

func TestSessions(t *testing.T) {
	database := openTest(t)
	u, err := database.CreateUser(models.User{Username: "alice", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.CreateSession("live", u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateSession("stale", u.ID, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, err := database.SessionUser("live"); err != nil || got.Username != "alice" {
		t.Errorf("live session = %+v, %v", got, err)
	}
	if _, err := database.SessionUser("stale"); !errors.Is(err, ErrNotFound) {
		t.Errorf("stale session: err = %v", err)
	}
	if err := database.DeleteSession("live"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.SessionUser("live"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted session: err = %v", err)
	}
	if err := database.DeleteUser("alice"); err != nil {
		t.Fatal(err)
	}
}

func TestLastLoginAndActiveSessions(t *testing.T) {
	database := openTest(t)
	u, err := database.CreateUser(models.User{Username: "alice", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if !u.LastLogin.IsZero() {
		t.Errorf("new user has a last login: %v", u.LastLogin)
	}
	at := time.Unix(1_700_000_900, 0)
	if err := database.SetLastLogin(u.ID, at); err != nil {
		t.Fatal(err)
	}
	if got, _ := database.UserByID(u.ID); !got.LastLogin.Equal(at) {
		t.Errorf("last login = %v, want %v", got.LastLogin, at)
	}
	if err := database.CreateSession("live", u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateSession("gone", u.ID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, err := database.ActiveSessions(); err != nil || n[u.ID] != 1 {
		t.Errorf("sessions = %v, %v", n, err)
	}
}
