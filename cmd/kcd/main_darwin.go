//go:build darwin

package main

import (
	"context"
	"os"
	"runtime"

	"github.com/bethropolis/kcd/internal/bluetooth/macbridge"
	"github.com/urfave/cli/v3"
)

// runApp runs the CLI. The daemon command additionally pumps the main
// run loop on the main OS thread: IOBluetooth host-controller power
// notifications only deliver while it is pumped (see
// internal/bluetooth/macbridge/watcher_darwin.go), so the daemon itself
// runs on a goroutine. Short-lived CLI commands run directly.
func runApp(app *cli.Command) error {
	if !hasDaemonCommand(os.Args[1:]) {
		return app.Run(context.Background(), os.Args)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	done := make(chan error, 1)
	go func() {
		done <- app.Run(context.Background(), os.Args)
	}()
	return macbridge.RunMainRunLoopUntil(done)
}

// hasDaemonCommand reports whether the daemon subcommand is being run.
// Global flags precede it; a token exactly "daemon" before "--" is a
// reliable-enough signal (a false positive only means the main loop gets
// pumped for a short-lived command, which returns as soon as it does).
func hasDaemonCommand(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "daemon" {
			return true
		}
	}
	return false
}
