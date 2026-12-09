package handlers

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/auth"
	"github.com/bloomyindev/ilots-manager/internal/templates"
)

var profileNotices = map[string]string{
	"password": "Password changed. Your other sessions were logged out.",
	"sessions": "Your other sessions were logged out.",
}

func (h *Handlers) profileView(u models.User, notice, errMsg string) (templates.ProfileView, error) {
	rooms, err := h.Rooms.OwnedBy(u.ID)
	if err != nil {
		return templates.ProfileView{}, err
	}
	sessions, err := h.Rooms.DB.ActiveSessions()
	if err != nil {
		return templates.ProfileView{}, err
	}
	return templates.ProfileView{User: u, Rooms: len(rooms), Sessions: sessions[u.ID],
		CanChangePassword: h.Local != nil && u.OIDCSub == "", Notice: notice, Error: errMsg}, nil
}

func (h *Handlers) renderProfile(w http.ResponseWriter, r *http.Request, status int, notice, errMsg string) {
	u, _ := auth.UserFrom(r.Context())
	v, err := h.profileView(u, notice, errMsg)
	if err != nil {
		fail(w, r, err)
		return
	}
	render(w, r, status, templates.Profile(v))
}

func (h *Handlers) profile(w http.ResponseWriter, r *http.Request) {
	h.renderProfile(w, r, http.StatusOK, profileNotices[r.URL.Query().Get("done")], "")
}

// changePassword asks for the current password, so a stolen session cookie can't lock the owner out.
func (h *Handlers) changePassword(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if h.Local == nil || u.OIDCSub != "" {
		http.NotFound(w, r)
		return
	}
	newPassword := r.PostFormValue("new")
	switch {
	case newPassword == "":
		h.renderProfile(w, r, http.StatusBadRequest, "", "The new password can't be empty.")
		return
	case newPassword != r.PostFormValue("confirm"):
		h.renderProfile(w, r, http.StatusBadRequest, "", "The two new passwords don't match.")
		return
	}
	if _, err := h.Local.Check(u.Username, r.PostFormValue("current")); errors.Is(err, db.ErrNotFound) {
		slog.Info("password change refused", "username", u.Username, "ip", remoteIP(r))
		h.renderProfile(w, r, http.StatusUnauthorized, "", "Wrong current password.")
		return
	} else if err != nil {
		fail(w, r, err)
		return
	}
	hash, err := auth.HashPassword(newPassword)
	if err == nil {
		err = h.Rooms.DB.SetPassword(u.Username, hash)
	}
	if err == nil {
		err = h.Auth.EndOtherSessions(r, u.ID)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/profile?done=password", http.StatusSeeOther)
}

func (h *Handlers) endOtherSessions(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.Auth.EndOtherSessions(r, u.ID); err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/profile?done=sessions", http.StatusSeeOther)
}
