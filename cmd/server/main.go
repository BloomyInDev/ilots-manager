package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
	opts := &slog.HandlerOptions{Level: cfg.Server.Log.Level}
	if cfg.Server.Log.Format == "json" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, opts)))
	} else {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, opts)))
	}

	cmd := &cli.Command{
		Name:  "ilots-manager",
		Usage: "host generated Archipelago multiworlds, one MultiServer.py per room",
		// Bare invocation (no subcommand) runs the server.
		Action: func(ctx context.Context, _ *cli.Command) error { return serve(cfg) },
		Commands: []*cli.Command{
			{
				Name:   "serve",
				Usage:  "run the HTTP server",
				Action: func(ctx context.Context, _ *cli.Command) error { return serve(cfg) },
			},
			{
				Name:     "user",
				Usage:    "manage accounts",
				Commands: []*cli.Command{userAdd(cfg), userList(cfg), userPasswd(cfg), userAdmin(cfg), userDelete(cfg)},
			},
			{
				Name:  "config",
				Usage: "inspect the configuration",
				Commands: []*cli.Command{
					{
						Name:   "print",
						Usage:  "list every setting, its ILOTS_* variable and the value it resolves to",
						Action: func(ctx context.Context, _ *cli.Command) error { return configPrint(cfg) },
					},
				},
			},
		},
	}

	if err := cmd.Run(context.Background(), os.Args); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}
