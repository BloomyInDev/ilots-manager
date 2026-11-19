package handlers

import (
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func (h *Handlers) Router(static fs.FS) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Recoverer)
	r.Use(middleware.CleanPath, middleware.StripSlashes)

	// GET and HEAD only: http.FileServer ignores the method and would serve a body for any verb.
	assets := http.StripPrefix("/static/", http.FileServerFS(static))
	r.Method(http.MethodGet, "/static/*", assets)
	r.Method(http.MethodHead, "/static/*", assets)

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	r.Get("/login", h.loginForm)
	r.Post("/login", h.loginSubmit)
	r.Post("/logout", h.logout)

	r.Mount("/rooms", h.RoomsRouter())

	r.Group(func(r chi.Router) {
		r.Use(h.Auth.RequireAdmin)
		r.Get("/", h.home)
	})
	return r
}
