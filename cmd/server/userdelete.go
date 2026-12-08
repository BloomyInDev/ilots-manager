package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/urfave/cli/v3"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
)

func userDelete(cfg config.Config) *cli.Command {
	return &cli.Command{
		Name:      "delete",
		Usage:     "delete an account that owns no room, and log it out",
		ArgsUsage: "<username>",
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
			switch err := database.DeleteUser(name); {
			case errors.Is(err, db.ErrNotFound):
				return fmt.Errorf("no account %q", name)
			case errors.Is(err, db.ErrUserOwnsRooms):
				return fmt.Errorf("%s still owns rooms: delete them first", name)
			default:
				return err
			}
		},
	}
}
