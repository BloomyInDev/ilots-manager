package handlers

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/a-h/templ"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/services/auth"
	"github.com/bloomyindev/ilots-manager/internal/services/cards"
	"github.com/bloomyindev/ilots-manager/internal/services/feed"
	"github.com/bloomyindev/ilots-manager/internal/services/live"
	"github.com/bloomyindev/ilots-manager/internal/services/modules"
	"github.com/bloomyindev/ilots-manager/internal/services/rooms"
	"github.com/bloomyindev/ilots-manager/internal/services/tracker"
	"github.com/bloomyindev/ilots-manager/internal/services/webclient"
)

type Handlers struct {
	Rooms   *rooms.Service
	Tracker *tracker.Service
	Feed    *feed.Service
	Modules *modules.Host
	Cards   *cards.Service
	Live    *live.Hub
	Client  *webclient.Service
	// Connected counts the players connected to a room, by game or by web client.
	Connected func(roomID string) int
	// Metrics serves /metrics; nil when no token is configured.
	Metrics http.Handler
	Auth    *auth.Service
	// auth.type picks one: the other is nil.
	Local  *auth.Local
	OIDC   *auth.OIDC
	Config config.Config
	// Started is when the server started, for uptime.
	Started   time.Time
	apVersion apVersion
}

func render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil {
		slog.Error("render", "path", r.URL.Path, "err", err)
	}
}

// fail logs the cause and shows a generic page: error text can carry paths and stderr.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	// Not errors.Is(err, context.Canceled): a subprocess killed with its request says "signal: killed".
	if r.Context().Err() != nil {
		slog.Debug("request canceled", "method", r.Method, "path", r.URL.Path, "err", err)
		return
	}
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}
