// Package auth holds account sessions and the per-room password cookies. How a user proves who
// they are lives in local.go (passwords) and oidc.go (an OpenID Connect provider).
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

const sessionCookie = "session"

type Service struct {
	DB            *db.DB
	SecureCookies bool
	SessionTTL    time.Duration

	// key signs room cookies. Random per process: a restart asks players for the password again.
	key []byte
}

func New(database *db.DB, secureCookies bool, sessionTTL time.Duration) (*Service, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return &Service{DB: database, SecureCookies: secureCookies, SessionTTL: sessionTTL, key: key}, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Service) StartSession(w http.ResponseWriter, user models.User) error {
	token, err := randomToken()
	if err != nil {
		return err
	}
	if err := s.DB.CreateSession(hashToken(token), user.ID, time.Now().Add(s.SessionTTL)); err != nil {
		return err
	}
	if err := s.DB.SetLastLogin(user.ID, time.Now()); err != nil {
		return err
	}
	s.setCookie(w, sessionCookie, token, "/", s.SessionTTL)
	return nil
}

// EndOtherSessions ends the user's sessions except the one this request came with.
func (s *Service) EndOtherSessions(r *http.Request, userID int64) error {
	var keep string
	if c, err := r.Cookie(sessionCookie); err == nil {
		keep = hashToken(c.Value)
	}
	return s.DB.DeleteOtherSessions(userID, keep)
}

func (s *Service) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.DB.DeleteSession(hashToken(c.Value)); err != nil {
			slog.Error("delete session", "err", err)
		}
	}
	s.setCookie(w, sessionCookie, "", "/", -1)
}

type userKey struct{}

// Session puts the logged-in user, if any, in the request context for UserFrom.
func (s *Service) Session(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookie); err == nil {
			u, err := s.DB.SessionUser(hashToken(c.Value))
			switch {
			case err == nil:
				r = r.WithContext(context.WithValue(r.Context(), userKey{}, u))
			case !errors.Is(err, db.ErrNotFound):
				slog.Error("load session", "err", err)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func UserFrom(ctx context.Context) (models.User, bool) {
	u, ok := ctx.Value(userKey{}).(models.User)
	return u, ok
}

func (s *Service) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := UserFrom(r.Context()); !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireAdmin answers 404 to anyone but an admin: to them the page doesn't exist.
func (s *Service) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := UserFrom(r.Context()); !ok || !u.Admin {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CanManage: the room's owner, or an admin.
func (s *Service) CanManage(r *http.Request, room models.Room) bool {
	u, ok := UserFrom(r.Context())
	return ok && (u.Admin || (room.OwnerID != nil && *room.OwnerID == u.ID))
}

// CanEnter: whoever can manage the room, anyone for a room without a password, or a cookie
// proving the current one.
func (s *Service) CanEnter(r *http.Request, room models.Room) bool {
	if room.Password == "" || s.CanManage(r, room) {
		return true
	}
	c, err := r.Cookie(roomCookie(room.ID))
	return err == nil && hmac.Equal([]byte(c.Value), []byte(s.roomToken(room)))
}

func (s *Service) Unlock(w http.ResponseWriter, room models.Room, password string) bool {
	if subtle.ConstantTimeCompare([]byte(password), []byte(room.Password)) != 1 {
		return false
	}
	s.setCookie(w, roomCookie(room.ID), s.roomToken(room), "/rooms/"+room.ID, 30*24*time.Hour)
	return true
}

// roomToken mixes the password in, so changing it locks out every cookie issued before.
func (s *Service) roomToken(room models.Room) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(room.ID + "\x00" + room.Password))
	return hex.EncodeToString(mac.Sum(nil))
}

func roomCookie(id string) string { return "room_" + id }

func (s *Service) setCookie(w http.ResponseWriter, name, value, path string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: path, MaxAge: int(maxAge.Seconds()),
		HttpOnly: true, Secure: s.SecureCookies, SameSite: http.SameSiteLaxMode})
}
