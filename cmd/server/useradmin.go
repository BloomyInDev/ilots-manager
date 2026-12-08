package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/urfave/cli/v3"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
)

func userAdmin(cfg config.Config) *cli.Command {
	return &cli.Command{
		Name:      "admin",
		Usage:     "make an account admin; for OIDC accounts, only when auth.oidc.admin_group is unset",
		ArgsUsage: "<username>",
		Flags:     []cli.Flag{&cli.BoolFlag{Name: "revoke", Usage: "take the admin role away instead"}},
		Action: func(_ context.Context, cmd *cli.Command) error {
			name, err := userArg(cmd)
			if err != nil {
				return err
			}
			database, err := openDB(cfg)
			if err != nil {
				return err
			}
			defer database.Close()
			if u, err := database.UserByName(name); err == nil && u.OIDCSub != "" && cfg.Auth.OIDC.AdminGroup != "" {
				return fmt.Errorf("%s logs in through OIDC: membership of %s decides, at each login",
					name, cfg.Auth.OIDC.AdminGroup)
			}
			err = database.SetAdmin(name, !cmd.Bool("revoke"))
			if errors.Is(err, db.ErrNotFound) {
				return fmt.Errorf("no account %q", name)
			}
			return err
		},
	}
}
