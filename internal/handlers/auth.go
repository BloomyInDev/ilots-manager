package handlers

import (
	"net/http"

	"github.com/bloomyindev/ilots-manager/internal/templates"
)

func (h *Handlers) loginForm(w http.ResponseWriter, r *http.Request) {
	if h.Auth.IsAdmin(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	render(w, r, http.StatusOK, templates.Login(false))
}

func (h *Handlers) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if !h.Auth.Login(w, r.PostFormValue("password")) {
		render(w, r, http.StatusUnauthorized, templates.Login(true))
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handlers) logout(w http.ResponseWriter, r *http.Request) {
	h.Auth.Logout(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
