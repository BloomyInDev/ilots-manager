package main

import (
	"fmt"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

func configPrint(cfg config.Config) error {
	for _, s := range cfg.Settings {
		fmt.Printf("%s\t%s\t%s\t%s\n", s.Key, s.Env, s.Value, s.Source)
	}
	return nil
}
