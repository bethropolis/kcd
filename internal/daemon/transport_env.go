package daemon

import (
	"crypto/tls"

	"github.com/bethropolis/kcd/internal/bluetooth"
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
	bluetooth         *bluetooth.Manager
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
}
