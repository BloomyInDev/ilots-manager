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
		Usage:     "make an account admin, for instance an OIDC one after its first login",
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
			err = database.SetAdmin(name, !cmd.Bool("revoke"))
			if errors.Is(err, db.ErrNotFound) {
				return fmt.Errorf("no account %q", name)
			}
			return err
		},
	}
}
