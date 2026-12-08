package auth

import (
	"errors"

	"golang.org/x/crypto/bcrypt"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

// Local checks the passwords of accounts made with the user CLI.
type Local struct {
	DB *db.DB
}

// dummyHash is compared against when the user doesn't exist, so a wrong name costs as much
// time as a wrong password and the response time doesn't reveal which names exist.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("no such user"), bcrypt.DefaultCost)

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

// Check returns the user whose password this is; an account without one never matches.
func (l Local) Check(username, password string) (models.User, error) {
	u, err := l.DB.UserByName(username)
	if errors.Is(err, db.ErrNotFound) || (err == nil && u.PasswordHash == "") {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return models.User{}, db.ErrNotFound
	}
	if err != nil {
		return models.User{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return models.User{}, db.ErrNotFound
	}
	return u, nil
}
