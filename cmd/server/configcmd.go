package main

import (
	"fmt"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

func configPrint() error {
	for _, v := range config.Describe() {
		fmt.Printf("%s\t%s\n", v.Name, v.Value)
	}
	return nil
}
