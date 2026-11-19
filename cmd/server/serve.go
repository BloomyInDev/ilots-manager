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
	"github.com/bloomyindev/ilots-manager/internal/services/apexport"
	"github.com/bloomyindev/ilots-manager/internal/services/auth"
	"github.com/bloomyindev/ilots-manager/internal/services/observer"
	"github.com/bloomyindev/ilots-manager/internal/services/rooms"
	"github.com/bloomyindev/ilots-manager/internal/services/runner"
)

// serve runs until SIGINT/SIGTERM/SIGQUIT, then stops every room so each one saves.
// SIGQUIT is caught because Go's default for it looks like a crash under a container runtime.
func serve(cfg config.Config) error {
	if cfg.AdminPassword == "" {
		return errors.New("ILOTS_ADMIN_PASSWORD is not set: nobody could log in to create a room")
	}
	if err := os.MkdirAll(cfg.RoomsDir(), 0o700); err != nil {
		return err
	}
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()

	authSvc, err := auth.New(cfg.AdminPassword, cfg.SecureCookies)
	if err != nil {
		return err
	}
	run := &runner.Runner{Python: cfg.Python, Archipelago: cfg.Archipelago, BindHost: cfg.BindHost,
		IdleShutdown: cfg.IdleShutdown, ReadyTimeout: 30 * time.Second}
	defer run.StopAll(15 * time.Second)
	// Deferred after StopAll so it runs first: observers leave before their rooms go down.
	obs := &observer.Observer{Alive: run.Running, Retry: 2 * time.Second}
	defer obs.Close()

	static, err := fs.Sub(assets.Static, "static")
	if err != nil {
		return fmt.Errorf("mount static assets: %w", err)
	}
	h := &handlers.Handlers{
		Rooms: &rooms.Service{DB: database, Runner: run, Observer: obs, Dir: cfg.RoomsDir(),
			Exporter: apexport.Exporter{Python: cfg.Python, Archipelago: cfg.Archipelago},
			PortMin:  cfg.PortMin, PortMax: cfg.PortMax},
		Auth:   authSvc,
		Config: cfg,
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
