package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

func newService(t *testing.T) *Service {
	t.Helper()
	s, err := New("admin-pw", false)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func requestWith(cookies []*http.Cookie) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/rooms/abc", nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	return r
}

func TestAdminLogin(t *testing.T) {
	s := newService(t)
	if s.Login(httptest.NewRecorder(), "wrong") {
		t.Fatal("wrong password accepted")
	}
	w := httptest.NewRecorder()
	if !s.Login(w, "admin-pw") {
		t.Fatal("right password refused")
	}
	r := requestWith(w.Result().Cookies())
	if !s.IsAdmin(r) {
		t.Fatal("session cookie not recognised")
	}
	s.Logout(httptest.NewRecorder(), r)
	if s.IsAdmin(r) {
		t.Error("session still valid after logout")
	}
}

func TestRoomCookie(t *testing.T) {
	s := newService(t)
	room := models.Room{ID: "abc", Password: "pw"}

	if s.CanEnter(requestWith(nil), room) {
		t.Fatal("entered a locked room without a cookie")
	}
	if s.Unlock(httptest.NewRecorder(), room, "nope") {
		t.Fatal("wrong room password accepted")
	}
	w := httptest.NewRecorder()
	s.Unlock(w, room, "pw")
	cookies := w.Result().Cookies()
	if !s.CanEnter(requestWith(cookies), room) {
		t.Fatal("cookie from Unlock not accepted")
	}

	room.Password = "changed"
	if s.CanEnter(requestWith(cookies), room) {
		t.Error("old cookie still opens the room after a password change")
	}
	other := models.Room{ID: "def", Password: "pw"}
	forged := &http.Cookie{Name: "room_def", Value: cookies[0].Value}
	if s.CanEnter(requestWith([]*http.Cookie{forged}), other) {
		t.Error("a cookie for one room opens another with the same password")
	}
	if !s.CanEnter(requestWith(nil), models.Room{ID: "open"}) {
		t.Error("a room without a password should be open")
	}
}
