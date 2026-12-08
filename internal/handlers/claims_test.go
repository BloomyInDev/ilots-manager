package handlers

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

func TestClaimedSlots(t *testing.T) {
	room := models.Room{ID: "abc"}
	slots := []models.Slot{{Slot: 1}, {Slot: 2}, {Slot: 3}}
	r := httptest.NewRequest(http.MethodGet, "/rooms/abc", nil)
	if got := claimedSlots(r, room, slots); got == nil || len(got) != 0 {
		t.Errorf("no cookie: %v", got)
	}
	r.AddCookie(&http.Cookie{Name: "slots_abc", Value: "3.x.1.9.3"})
	if got := claimedSlots(r, room, slots); !slices.Equal(got, []int{1, 3}) {
		t.Errorf("claimed = %v, want [1 3]: unknown slots and junk dropped", got)
	}
}
