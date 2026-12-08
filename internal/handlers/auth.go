package handlers

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/services/auth"
	"github.com/bloomyindev/ilots-manager/internal/templates"
)

func (h *Handlers) loginView(msg string) templates.LoginView {
	v := templates.LoginView{Local: h.Local != nil, Error: msg}
	if h.OIDC != nil {
		v.OIDCLabel = h.OIDC.Label
	}
	return v
}

func (h *Handlers) loginForm(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.UserFrom(r.Context()); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	render(w, r, http.StatusOK, templates.Login(h.loginView("")))
}

func (h *Handlers) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if h.Local == nil {
		http.NotFound(w, r)
		return
	}
	u, err := h.Local.Check(r.PostFormValue("username"), r.PostFormValue("password"))
	if errors.Is(err, db.ErrNotFound) {
		slog.Info("login failed", "username", r.PostFormValue("username"), "ip", remoteIP(r))
		render(w, r, http.StatusUnauthorized, templates.Login(h.loginView("Wrong username or password.")))
		return
	}
	if err == nil {
		err = h.Auth.StartSession(w, u)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handlers) oidcStart(w http.ResponseWriter, r *http.Request) {
	if h.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	h.OIDC.Redirect(w, r)
}

func (h *Handlers) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if h.OIDC == nil {
		http.NotFound(w, r)
		return
	}
	u, err := h.OIDC.Callback(w, r)
	if errors.Is(err, auth.ErrOIDCLogin) {
		slog.Warn("oidc login refused", "err", err)
		render(w, r, http.StatusUnauthorized, templates.Login(h.loginView("Single sign-on failed. Try again.")))
		return
	}
	if err == nil {
		err = h.Auth.StartSession(w, u)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handlers) logout(w http.ResponseWriter, r *http.Request) {
	h.Auth.Logout(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
