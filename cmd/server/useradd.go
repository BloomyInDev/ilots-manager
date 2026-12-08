package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
	"github.com/bloomyindev/ilots-manager/internal/models"
	"github.com/bloomyindev/ilots-manager/internal/services/auth"
)

func userAdd(cfg config.Config) *cli.Command {
	return &cli.Command{
		Name:      "add",
		Usage:     "create a local account; the password is read from the terminal or stdin",
		ArgsUsage: "<username>",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "admin", Usage: "the account sees and manages every room"},
			&cli.BoolFlag{Name: "exist-ok", Usage: "succeed without change when the username is taken"},
		},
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
			if _, err := database.UserByName(name); err == nil && cmd.Bool("exist-ok") {
				return nil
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
			_, err = database.CreateUser(models.User{Username: name, PasswordHash: hash, Admin: cmd.Bool("admin"),
				CreatedAt: time.Now()})
			if errors.Is(err, db.ErrUsernameTaken) {
				return fmt.Errorf("%q is taken", name)
			}
			if err == nil {
				fmt.Printf("created %s\n", name)
			}
			return err
		},
	}
}
