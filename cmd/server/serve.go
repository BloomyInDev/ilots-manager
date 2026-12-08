package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/assets"
	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/handlers"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/apexport"
	"github.com/bloomyindev/ilots-manager/internal/services/auth"
	"github.com/bloomyindev/ilots-manager/internal/services/feed"
	"github.com/bloomyindev/ilots-manager/internal/services/modules"
	"github.com/bloomyindev/ilots-manager/internal/services/observer"
	"github.com/bloomyindev/ilots-manager/internal/services/rooms"
	"github.com/bloomyindev/ilots-manager/internal/services/runner"
	"github.com/bloomyindev/ilots-manager/internal/services/tracker"
)

// serve runs until SIGINT/SIGTERM/SIGQUIT, then stops every room so each one saves.
// SIGQUIT is caught because Go's default for it looks like a crash under a container runtime.
func serve(cfg config.Config) error {
	if err := os.MkdirAll(cfg.RoomsDir(), 0o700); err != nil {
		return err
	}
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()

	authSvc, err := auth.New(database, cfg.SecureCookies)
	if err != nil {
		return err
	}
	var local *auth.Local
	if cfg.AuthEnabled("local") {
		local = &auth.Local{DB: database}
		if users, err := database.Users(); err == nil && len(users) == 0 {
			slog.Warn("no account yet: create one with `ilots-manager user add --admin <name>`")
		}
	}
	var oidcLogin *auth.OIDC
	if cfg.AuthEnabled("oidc") {
		if oidcLogin, err = auth.NewOIDC(context.Background(), cfg.OIDC, database, cfg.SecureCookies); err != nil {
			return err
		}
	}
	run := &runner.Runner{Python: cfg.Python, Archipelago: cfg.Archipelago, BindHost: cfg.BindHost,
		IdleShutdown: cfg.IdleShutdown, ReadyTimeout: 30 * time.Second}
	defer run.StopAll(15 * time.Second)
	// Deferred after StopAll so it runs first: observers leave before their rooms go down.
	mods := &modules.Host{DB: database, Say: run.Command}
	if err := mods.Load(context.Background(), cfg.Modules); err != nil {
		return err
	}
	defer mods.Close(context.Background())
	obs := &observer.Observer{Alive: run.Running, Retry: 2 * time.Second,
		Record: func(roomID, typ string, payload []byte) {
			ev := models.Event{RoomID: roomID, Time: time.Now(), Type: typ, Payload: payload}
			var err error
			if ev.ID, err = database.AddEvent(ev); err != nil {
				slog.Error("record event", "room", roomID, "type", typ, "err", err)
				return
			}
			room, err := database.Room(roomID)
			if err != nil {
				slog.Error("record event", "room", roomID, "err", err)
				return
			}
			mods.Dispatch(context.Background(), room, ev)
		}}
	defer obs.Close()

	static, err := fs.Sub(assets.Static, "static")
	if err != nil {
		return fmt.Errorf("mount static assets: %w", err)
	}
	exporter := apexport.Exporter{Python: cfg.Python, Archipelago: cfg.Archipelago}
	roomSvc := &rooms.Service{DB: database, Runner: run, Observer: obs, Dir: cfg.RoomsDir(),
		Exporter: exporter, PortMin: cfg.PortMin, PortMax: cfg.PortMax}
	// A tracker visit makes a running room save at most every 10 s, so it lags by that much.
	trackerSvc := &tracker.Service{Rooms: roomSvc, Exporter: exporter, SaveEvery: 10 * time.Second, SaveWait: 2 * time.Second}
	h := &handlers.Handlers{
		Rooms:   roomSvc,
		Tracker: trackerSvc,
		Feed:    &feed.Service{DB: database, Tracker: trackerSvc},
		Modules: mods,
		Auth:    authSvc,
		Local:   local,
		OIDC:    oidcLogin,
		Config:  cfg,
	}

	srv := &http.Server{Addr: cfg.Addr, Handler: h.Router(static), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT)
	defer stop()

	errc := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.Addr)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
