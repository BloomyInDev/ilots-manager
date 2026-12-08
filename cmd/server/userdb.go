package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"

	"github.com/bloomyindev/ilots-manager/internal/config"
	"github.com/bloomyindev/ilots-manager/internal/db"
)

// openDB is for the user commands, which run beside a live server: SQLite's WAL allows that.
func openDB(cfg config.Config) (*db.DB, error) {
	if err := os.MkdirAll(cfg.Paths.Data, 0o700); err != nil {
		return nil, err
	}
	return db.Open(cfg.DBPath())
}

// userArg is the one username the user commands take.
func userArg(cmd *cli.Command) (string, error) {
	if cmd.Args().Len() != 1 {
		return "", errors.New("give one username")
	}
	return strings.TrimSpace(cmd.Args().First()), nil
}

func requireLocal(cfg config.Config) error {
	if cfg.Auth.Type != "local" {
		return errors.New("auth.type is " + cfg.Auth.Type + ": local passwords are only used with auth.type local")
	}
	return nil
}

// readPassword asks twice on a terminal; piped, it reads one line, for scripts such as make dev.
func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password on stdin")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	var pw [2]string
	for i, prompt := range []string{"Password: ", "Again: "} {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		pw[i] = string(b)
	}
	if pw[0] != pw[1] {
		return "", errors.New("the passwords differ")
	}
	return pw[0], nil
}
