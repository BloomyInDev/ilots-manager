package main

import (
	"fmt"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

func configPrint() error {
	settings, err := config.Describe()
	if err != nil {
		return err
	}
	for _, s := range settings {
		fmt.Printf("%s\t%s\t%s\t%s\n", s.Key, s.Env, s.Value, s.Source)
	}
	return nil
}
