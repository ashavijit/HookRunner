package main

import (
	"errors"
	"os"

	"github.com/ashavijit/hookrunner/internal/cli"
)

func run() int {
	if err := cli.Execute(); err != nil {
		var exitErr *cli.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.Code
		}
		return 1
	}
	return 0
}

func main() {
	os.Exit(run())
}
