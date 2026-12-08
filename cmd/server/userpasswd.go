package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/urfave/cli/v3"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/services/auth"
)

func userPasswd(cfg config.Config) *cli.Command {
	return &cli.Command{
		Name:      "passwd",
		Usage:     "set an account's local password",
		ArgsUsage: "<username>",
		Action: func(_ context.Context, cmd *cli.Command) error {
			if err := requireLocal(cfg); err != nil {
				return err
			}
			name, err := userArg(cmd)
			if err != nil {
				return err
			}
			database, err := openDB(cfg)
			if err != nil {
				return err
			}
			defer database.Close()
			if _, err := database.UserByName(name); errors.Is(err, db.ErrNotFound) {
				return fmt.Errorf("no account %q", name)
			}
			password, err := readPassword()
			if err != nil {
				return err
			}
			if password == "" {
				return errors.New("empty password")
			}
			hash, err := auth.HashPassword(password)
			if err != nil {
				return err
			}
			return database.SetPassword(name, hash)
		},
	}
}
