//go:build darwin

package main

import (
	"context"
	"os"
	"runtime"
	"strings"

	"github.com/bethropolis/kcd/internal/bluetooth/macbridge"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/daemon"
)

func runDaemon(ctx context.Context, cfg *config.Config) error {
	if !cfg.Bluetooth.Enabled {
		return daemon.Run(ctx, cfg)
	}
	macbridge.UseMainRunLoop(true)
	defer macbridge.UseMainRunLoop(false)
	return daemon.Run(ctx, cfg)
}

func runApp(app interface {
	Run(context.Context, []string) error
}, args []string) error {
	daemonCommand := false
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--config" || arg == "--instance" || arg == "--log-level" {
			i++
			continue
		}
		if len(arg) > 0 && arg[0] == '-' {
			continue
		}
		daemonCommand = arg == "daemon"
		break
	}
	if !daemonCommand || !daemonBluetoothEnabled(args) {
		return app.Run(context.Background(), args)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	done := make(chan error, 1)
	go func() { done <- app.Run(context.Background(), args) }()
	return macbridge.RunMainRunLoopUntil(done)
}

func daemonBluetoothEnabled(args []string) bool {
	instance := os.Getenv("KCD_INSTANCE")
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--instance" && i+1 < len(args) {
			instance = args[i+1]
			i++
		} else if strings.HasPrefix(arg, "--instance=") {
			instance = strings.TrimPrefix(arg, "--instance=")
		}
	}
	oldInstance, hadInstance := os.LookupEnv("KCD_INSTANCE")
	if instance != "" {
		_ = os.Setenv("KCD_INSTANCE", instance)
	} else {
		_ = os.Unsetenv("KCD_INSTANCE")
	}
	defer func() {
		if hadInstance {
			_ = os.Setenv("KCD_INSTANCE", oldInstance)
		} else {
			_ = os.Unsetenv("KCD_INSTANCE")
		}
	}()
	path := os.Getenv("KCD_CONFIG")
	if path == "" {
		path = config.DefaultConfigPath()
	}
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--config" && i+1 < len(args) {
			path = args[i+1]
			i++
		} else if strings.HasPrefix(arg, "--config=") {
			path = strings.TrimPrefix(arg, "--config=")
		}
	}
	cfg, err := config.Load(path)
	return err == nil && cfg.Bluetooth.Enabled
}
