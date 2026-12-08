package main

import (
	"context"
	"fmt"

	"github.com/urfave/cli/v3"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

func userList(cfg config.Config) *cli.Command {
	return &cli.Command{
		Name:  "list",
		Usage: "list every account",
		Action: func(_ context.Context, _ *cli.Command) error {
			database, err := openDB(cfg)
			if err != nil {
				return err
			}
			defer database.Close()
			users, err := database.Users()
			if err != nil {
				return err
			}
			for _, u := range users {
				kind := "local"
				if u.OIDCSub != "" {
					kind = "oidc"
				}
				role := ""
				if u.Admin {
					role = "admin"
				}
				fmt.Printf("%s\t%s\t%s\n", u.Username, kind, role)
			}
			return nil
		},
	}
}
