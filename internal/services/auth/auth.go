// Package auth holds the owner's session and the per-room password cookies.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"sync"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

const adminCookie = "session"

type Service struct {
	AdminPassword string
	SecureCookies bool

	// key signs room cookies. Random per process: a restart asks players for the password again.
	key []byte

	mu       sync.Mutex
	sessions map[string]time.Time
}

const sessionTTL = 7 * 24 * time.Hour

func New(adminPassword string, secureCookies bool) (*Service, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return &Service{AdminPassword: adminPassword, SecureCookies: secureCookies, key: key,
		sessions: map[string]time.Time{}}, nil
}

func (s *Service) Login(w http.ResponseWriter, password string) bool {
	if subtle.ConstantTimeCompare([]byte(password), []byte(s.AdminPassword)) != 1 {
		return false
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return false
	}
	value := hex.EncodeToString(token)
	s.mu.Lock()
	s.sessions[value] = time.Now().Add(sessionTTL)
	s.mu.Unlock()
	s.setCookie(w, adminCookie, value, "/", sessionTTL)
	return true
}

func (s *Service) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(adminCookie); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	s.setCookie(w, adminCookie, "", "/", -1)
}

func (s *Service) IsAdmin(r *http.Request) bool {
	c, err := r.Cookie(adminCookie)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	expires, ok := s.sessions[c.Value]
	if !ok || time.Now().After(expires) {
		delete(s.sessions, c.Value)
		return false
	}
	return true
}

func (s *Service) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.IsAdmin(r) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CanEnter: the owner, anyone for a room without a password, or a cookie proving the current one.
func (s *Service) CanEnter(r *http.Request, room models.Room) bool {
	if room.Password == "" || s.IsAdmin(r) {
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
