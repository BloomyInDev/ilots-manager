package auth

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
)

func openDB(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func newService(t *testing.T) *Service {
	t.Helper()
	s, err := New(openDB(t), false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func addUser(t *testing.T, database *db.DB, name, password string, admin bool) models.User {
	t.Helper()
	hash := ""
	if password != "" {
		var err error
		if hash, err = HashPassword(password); err != nil {
			t.Fatal(err)
		}
	}
	u, err := database.CreateUser(models.User{Username: name, PasswordHash: hash, Admin: admin, CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func requestWith(cookies []*http.Cookie) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/rooms/abc", nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	return r
}

// withSession runs r through the Session middleware and returns it as the handler saw it.
func withSession(s *Service, r *http.Request) *http.Request {
	var seen *http.Request
	s.Session(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r })).
		ServeHTTP(httptest.NewRecorder(), r)
	return seen
}

func TestSessionLifecycle(t *testing.T) {
	s := newService(t)
	alice := addUser(t, s.DB, "alice", "pw", false)

	w := httptest.NewRecorder()
	if err := s.StartSession(w, alice); err != nil {
		t.Fatal(err)
	}
	cookies := w.Result().Cookies()
	r := withSession(s, requestWith(cookies))
	if u, ok := UserFrom(r.Context()); !ok || u.ID != alice.ID {
		t.Fatalf("session user = %+v, %v", u, ok)
	}

	s.Logout(httptest.NewRecorder(), requestWith(cookies))
	if _, ok := UserFrom(withSession(s, requestWith(cookies)).Context()); ok {
		t.Error("the session outlived its logout")
	}
}

func TestLocalCheck(t *testing.T) {
	database := openDB(t)
	addUser(t, database, "alice", "correct horse", false)
	addUser(t, database, "sso", "", false)
	l := Local{DB: database}
	if u, err := l.Check("Alice", "correct horse"); err != nil || u.Username != "alice" {
		t.Errorf("right password: %+v, %v", u, err)
	}
	for _, c := range [][2]string{{"alice", "wrong"}, {"nobody", "correct horse"}, {"sso", ""}} {
		if _, err := l.Check(c[0], c[1]); err == nil {
			t.Errorf("%q / %q logged in", c[0], c[1])
		}
	}
}

func TestCanManageAndEnter(t *testing.T) {
	s := newService(t)
	owner := addUser(t, s.DB, "owner", "pw", false)
	admin := addUser(t, s.DB, "admin", "pw", true)
	other := addUser(t, s.DB, "other", "pw", false)
	room := models.Room{ID: "abc", Password: "secret", OwnerID: &owner.ID}

	as := func(u models.User) *http.Request {
		w := httptest.NewRecorder()
		if err := s.StartSession(w, u); err != nil {
			t.Fatal(err)
		}
		return withSession(s, requestWith(w.Result().Cookies()))
	}
	if !s.CanManage(as(owner), room) || !s.CanManage(as(admin), room) {
		t.Error("owner or admin cannot manage")
	}
	if s.CanManage(as(other), room) || s.CanManage(requestWith(nil), room) {
		t.Error("someone else can manage")
	}
	if !s.CanEnter(as(owner), room) || s.CanEnter(as(other), room) {
		t.Error("entering without the password")
	}

	if s.Unlock(httptest.NewRecorder(), room, "wrong") {
		t.Fatal("wrong password unlocked")
	}
	w := httptest.NewRecorder()
	if !s.Unlock(w, room, "secret") {
		t.Fatal("right password refused")
	}
	cookies := w.Result().Cookies()
	if !s.CanEnter(requestWith(cookies), room) {
		t.Error("cookie not accepted")
	}
	changed := room
	changed.Password = "new"
	if s.CanEnter(requestWith(cookies), changed) {
		t.Error("cookie survived a password change")
	}
	if !s.CanEnter(requestWith(nil), models.Room{ID: "open"}) {
		t.Error("open room refused")
	}
}
