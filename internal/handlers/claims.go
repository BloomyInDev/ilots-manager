package handlers

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

// Players share the room password, so a claim is only the visitor's word: nothing is gated on it.

func claimCookie(roomID string) string { return "slots_" + roomID }

// claimedSlots are the slots this browser said it plays, among the room's.
func claimedSlots(r *http.Request, room models.Room, slots []models.Slot) []int {
	out := []int{}
	c, err := r.Cookie(claimCookie(room.ID))
	if err != nil {
		return out
	}
	for field := range strings.SplitSeq(c.Value, ".") {
		n, err := strconv.Atoi(field)
		if err == nil && !slices.Contains(out, n) &&
			slices.ContainsFunc(slots, func(s models.Slot) bool { return s.Slot == n }) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

func (h *Handlers) claimSlot(w http.ResponseWriter, r *http.Request) {
	room, slots, ok := h.loadRoom(w, r)
	if !ok {
		return
	}
	if !h.Auth.CanEnter(r, room) {
		http.NotFound(w, r)
		return
	}
	slot, err := strconv.Atoi(r.PostFormValue("slot"))
	if err != nil || !slices.ContainsFunc(slots, func(s models.Slot) bool { return s.Slot == slot }) {
		http.Error(w, "no such slot", http.StatusBadRequest)
		return
	}
	mine := slices.DeleteFunc(claimedSlots(r, room, slots), func(n int) bool { return n == slot })
	if r.PostFormValue("mine") == "true" {
		mine = append(mine, slot)
	}
	fields := make([]string, len(mine))
	for i, n := range mine {
		fields[i] = strconv.Itoa(n)
	}
	http.SetCookie(w, &http.Cookie{Name: claimCookie(room.ID), Value: strings.Join(fields, "."),
		Path: "/rooms/" + room.ID, MaxAge: int((365 * 24 * time.Hour).Seconds()), HttpOnly: true,
		Secure: h.Config.Server.SecureCookies, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/rooms/"+room.ID, http.StatusSeeOther)
}
