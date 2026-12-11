package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
)

func TestStateLockHeldForDaemonLifetime(t *testing.T) {
	cfg := config.Defaults()
	cfg.StateDir = t.TempDir()
	devices := device.NewRegistry(nil)
	ctx, cancel := context.WithCancel(context.Background())

	sm, _, _, err := initStateManager(ctx, cfg, devices, log.Nop())
	if err != nil {
		t.Fatalf("initStateManager: %v", err)
	}

	if _, err := config.AcquireStateLock(cfg.StatePath()); !errors.Is(err, config.ErrStateLocked) {
		t.Fatalf("second acquire while running = %v, want ErrStateLocked", err)
	}

	cancel()
	sm.wait()

	lock, err := config.AcquireStateLock(cfg.StatePath())
	if err != nil {
		t.Fatalf("acquire after shutdown: %v", err)
	}
	_ = lock.Close()
}
