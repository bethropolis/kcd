//go:build !darwin

package main

import (
	"context"
	"os"

	"github.com/urfave/cli/v3"
)

// runApp runs the CLI directly. Only darwin needs the main run loop
// pumped for the daemon (IOBluetooth power notifications); see
// main_darwin.go.
func runApp(app *cli.Command) error {
	return app.Run(context.Background(), os.Args)
}
