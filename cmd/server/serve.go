package main

import (
	"context"
	"encoding/json"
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
	"github.com/bloomyindev/ilots-manager/internal/services/cards"
	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
	"github.com/bloomyindev/ilots-manager/internal/services/feed"
	"github.com/bloomyindev/ilots-manager/internal/services/live"
	"github.com/bloomyindev/ilots-manager/internal/services/metrics"
	"github.com/bloomyindev/ilots-manager/internal/services/modules"
	"github.com/bloomyindev/ilots-manager/internal/services/observer"
	"github.com/bloomyindev/ilots-manager/internal/services/proxy"
	"github.com/bloomyindev/ilots-manager/internal/services/rooms"
	"github.com/bloomyindev/ilots-manager/internal/services/runner"
	"github.com/bloomyindev/ilots-manager/internal/services/tracker"
	"github.com/bloomyindev/ilots-manager/internal/services/webclient"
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

	authSvc, err := auth.New(database, cfg.Server.SecureCookies, cfg.Auth.SessionTTL)
	if err != nil {
		return err
	}
	var local *auth.Local
	var oidcLogin *auth.OIDC
	switch cfg.Auth.Type {
	case "local":
		local = &auth.Local{DB: database}
		if users, err := database.Users(); err == nil && len(users) == 0 {
			slog.Warn("no account yet: create one with `ilots-manager user add --admin <name>`")
		}
	case "oidc":
		if oidcLogin, err = auth.NewOIDC(context.Background(), cfg.Auth.OIDC, cfg.Server.PublicURL, database,
			cfg.Server.SecureCookies); err != nil {
			return err
		}
	}
	eps := &entrypoints.Service{DB: database, List: cfg.Entrypoints}
	if err := eps.Prune(); err != nil {
		return err
	}
	run := &runner.Runner{Python: cfg.Paths.Python, Archipelago: cfg.Paths.Archipelago,
		IdleShutdown: cfg.Rooms.IdleShutdown, ReadyTimeout: cfg.Rooms.StartTimeout}
	defer run.StopAll(15 * time.Second)
	// Deferred after StopAll so it runs first: observers leave before their rooms go down.
	bounceFailure := map[string]modules.Policy{}
	for id, p := range cfg.Modules.BounceFailure {
		bounceFailure[id] = modules.Policy(p)
	}
	mods := &modules.Host{DB: database, Say: run.Command, Running: run.Running, Timeout: cfg.Modules.Timeout,
		Settings: cfg.Modules.Settings, EnabledByDefault: cfg.Modules.EnabledByDefault,
		BounceTimeout: cfg.Modules.BounceTimeout, BounceFailure: bounceFailure,
		CacheDir: cfg.ModuleCacheDir()}
	exporter := apexport.Exporter{Python: cfg.Paths.Python, Archipelago: cfg.Paths.Archipelago}
	upstream, err := exporter.Commands(context.Background())
	if err != nil {
		return fmt.Errorf("read MultiServer's chat commands: %w", err)
	}
	for _, c := range upstream {
		mods.Upstream = append(mods.Upstream, modules.Command{Name: c.Name, Args: c.Args, Help: c.Doc})
	}
	if err := mods.Load(context.Background(), cfg.Paths.Modules); err != nil {
		return err
	}
	defer mods.Close(context.Background())
	hub := live.New()
	mods.TileChanged = hub.TileChanged
	mods.Send = func(roomID, module string, data json.RawMessage) {
		hub.Send(roomID, live.Message{Module: module, Data: data})
	}
	var obs *observer.Observer
	stats := metrics.New(metrics.Sources{
		Rooms: func() (int, error) {
			rooms, err := database.Rooms()
			return len(rooms), err
		},
		Awake: run.Awake,
		Online: func(roomID string) int {
			n := 0
			for _, st := range obs.States(roomID) {
				if st.Online {
					n++
				}
			}
			return n
		},
		Modules: mods.Modules,
	})
	record := func(roomID, typ string, payload []byte) {
		ev := models.Event{RoomID: roomID, Time: time.Now(), Type: typ, Payload: payload}
		var err error
		if ev.ID, err = database.AddEvent(ev); err != nil {
			slog.Error("record event", "room", roomID, "type", typ, "err", err)
			return
		}
		stats.Recorded(typ)
		hub.Notify(roomID)
		room, err := database.Room(roomID)
		if err != nil {
			slog.Error("record event", "room", roomID, "err", err)
			return
		}
		mods.Dispatch(context.Background(), room, ev)
	}
	run.OnReady = func(id string) {
		hub.Notify(id)
		record(id, "RoomWake", lifecycle("The room woke up."))
	}
	run.OnExit = func(id string, ready bool) {
		if err := eps.Release(id); err != nil {
			slog.Error("release room addresses", "room", id, "err", err)
		}
		hub.Notify(id)
		if ready {
			record(id, "RoomSleep", lifecycle("The room went to sleep."))
		}
	}
	obs = &observer.Observer{Alive: run.Running, Retry: 2 * time.Second, Record: record, Changed: hub.Notify,
		Goal: func(roomID string, slot int) {
			if err := database.MarkGoal(roomID, slot, time.Now()); err != nil {
				slog.Error("save goal", "room", roomID, "slot", slot, "err", err)
			}
		},
		Released: func(roomID string, slot int) {
			if err := database.MarkReleased(roomID, slot, time.Now()); err != nil {
				slog.Error("save release", "room", roomID, "slot", slot, "err", err)
			}
		}}
	mods.Presence = func(roomID string) map[int]modules.Presence {
		states := obs.States(roomID)
		if states == nil {
			return nil
		}
		out := make(map[int]modules.Presence, len(states))
		for slot, st := range states {
			out[slot] = modules.Presence{Online: st.Online, Goal: st.Goal}
		}
		return out
	}
	mods.StartTicks(run.Awake)
	defer obs.Close()

	static, err := fs.Sub(assets.Static, "static")
	if err != nil {
		return fmt.Errorf("mount static assets: %w", err)
	}
	roomSvc := &rooms.Service{DB: database, Runner: run, Observer: obs, Entrypoints: eps, Dir: cfg.RoomsDir(),
		Exporter: exporter, Changed: hub.Notify}
	// A tracker visit makes a running room save at most every 10 s, so it lags by that much.
	trackerSvc := &tracker.Service{Rooms: roomSvc, Exporter: exporter, SaveEvery: 10 * time.Second, SaveWait: 2 * time.Second}
	feedSvc := &feed.Service{DB: database, Tracker: trackerSvc}
	mods.Locations = trackerSvc.Locations
	mods.Describe = func(ctx context.Context, ev models.Event) ([]modules.Part, error) {
		line, err := feedSvc.Describe(ctx, ev)
		parts := make([]modules.Part, len(line.Parts))
		for i, p := range line.Parts {
			parts[i] = modules.Part{Text: p.Text, Class: p.Class, Slot: p.Slot}
		}
		return parts, err
	}
	gameProxy := &proxy.Proxy{Rooms: roomSvc, Entrypoints: eps, PublicURL: cfg.Server.PublicURL,
		WakeTimeout: cfg.Rooms.StartTimeout, Bounces: mods, Commands: mods,
		Record: record, Changed: hub.Notify}
	if err := gameProxy.Start(); err != nil {
		return err
	}
	// Deferred after StopAll so it runs first: no player reaches a room while rooms stop.
	defer gameProxy.Close(context.Background())
	webClient := &webclient.Service{Commands: mods}
	h := &handlers.Handlers{
		Rooms:   roomSvc,
		Tracker: trackerSvc,
		Feed:    feedSvc,
		Modules: mods,
		Cards:   &cards.Service{DB: database, Modules: mods},
		Live:    hub,
		Client:  webClient,
		Connected: func(roomID string) int {
			return gameProxy.Clients(roomID) + webClient.Clients(roomID)
		},
		Metrics: metricsHandler(stats, cfg.Server.MetricsToken),
		Auth:    authSvc,
		Local:   local,
		OIDC:    oidcLogin,
		Config:  cfg,
		Started: time.Now(),
	}

	srv := &http.Server{Addr: cfg.Server.Addr, Handler: h.Router(static), ReadHeaderTimeout: 10 * time.Second}
	// Room pages hold a stream open: Shutdown would wait for them forever.
	srv.RegisterOnShutdown(hub.Close)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT)
	defer stop()

	errc := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.Server.Addr)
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

// lifecycle is the payload of an event the server logs itself, shaped like a PrintJSON so the feed
// prints it as is.
func lifecycle(text string) []byte {
	payload, _ := json.Marshal(map[string]any{"data": []map[string]string{{"text": text}}})
	return payload
}

func metricsHandler(m *metrics.Metrics, token string) http.Handler {
	if token == "" {
		return nil
	}
	return m.Handler(token)
}
