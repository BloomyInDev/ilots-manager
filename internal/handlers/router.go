package handlers

import (
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/bloomyindev/ilots-manager/internal/services/auth"
)

func (h *Handlers) Router(static fs.FS) http.Handler {
	r := chi.NewRouter()
	r.Use(clientIP(h.Config.Server.TrustedProxies), middleware.RequestID, middleware.Recoverer)
	r.Use(middleware.CleanPath, middleware.StripSlashes)
	r.Use(h.Auth.Session)

	// GET and HEAD only: http.FileServer ignores the method and would serve a body for any verb.
	assets := http.StripPrefix("/static/", http.FileServerFS(static))
	r.Method(http.MethodGet, "/static/*", assets)
	r.Method(http.MethodHead, "/static/*", assets)

	r.Get("/modules/{module}/{hash}/*", h.moduleAsset)

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	if h.Metrics != nil {
		r.Method(http.MethodGet, "/metrics", h.Metrics)
	}
	r.Get("/login", h.loginForm)
	r.Post("/login", h.loginSubmit)
	r.Post("/logout", h.logout)
	r.Get("/auth/oidc", h.oidcStart)
	r.Get(auth.CallbackPath, h.oidcCallback)

	r.Mount("/rooms", h.RoomsRouter())

	r.Group(func(r chi.Router) {
		r.Use(h.Auth.RequireUser)
		r.Get("/", h.home)
		r.Get("/profile", h.profile)
		r.Post("/profile/password", h.changePassword)
		r.Post("/profile/sessions", h.endOtherSessions)
	})
	r.Route("/admin", func(r chi.Router) {
		r.Use(h.Auth.RequireAdmin)
		r.Get("/", h.adminOverview)
		r.Get("/rooms", h.adminRoomList)
		r.Get("/entrypoints", h.adminEntrypoints)
		r.Get("/users", h.adminUsers)
		r.Get("/activity", h.adminActivity)
		r.Get("/modules", h.adminModules)
		r.Get("/system", h.adminSystem)
	})
	return r
}
