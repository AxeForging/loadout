package main

import (
	"context"
	"fmt"
	"os"

	"github.com/AxeForging/loadout/internal/app"
	"github.com/AxeForging/loadout/internal/safetext"
)

func main() {
	if err := app.New().Run(context.Background(), os.Args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %s\n", safetext.Text(err.Error())) // errors repeat git's output
		os.Exit(1)
	}
}
