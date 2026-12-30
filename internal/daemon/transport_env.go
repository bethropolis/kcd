package daemon

import (
	"crypto/tls"
	"sync/atomic"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
)

// transportEnv consolidates shared dependencies across the transport subsystem.
type transportEnv struct {
	tls               *tls.Config
	identity          *protocol.Packet
	bluetoothIdentity *protocol.Packet
	bluetooth         bluetoothManager
	devices           *device.Registry
	plugins           *plugin.Registry
	localID           string
	cfg               *config.Config
	logger            log.Logger
	// requestSave debounces a devices.json write after a transport change.
	// Nil in tests and in paths that never own persistent state.
	requestSave func()
	// bluetoothReady overrides the manager's availability in tests; nil uses
	// the real BlueZ profile state.
	bluetoothReady func() bool
	// liveLogLevel is the log level currently applied to the logger,
	// updated on SIGHUP reload. Atomic because reload and config_get run
	// on different goroutines; nil falls back to the startup config.
	liveLogLevel atomic.Pointer[string]
}

// setLiveLogLevel records the level a reload applied to logger.
func (env *transportEnv) setLiveLogLevel(level string) {
	env.liveLogLevel.Store(&level)
}

// currentLogLevel returns the applied log level, or the startup config
// value before any reload.
func (env *transportEnv) currentLogLevel() string {
	if level := env.liveLogLevel.Load(); level != nil {
		return *level
	}
	if env.cfg != nil {
		return env.cfg.LogLevel
	}
	return ""
}
