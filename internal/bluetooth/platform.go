// Package bluetooth implements the KDE Connect Bluetooth transport over the
// platform RFCOMM backend and the upstream multiplexing protocol v1.
//
// Linux is backed by BlueZ's Profile1 API. macOS is backed by IOBluetooth
// through the macbridge package and stays outgoing-only until incoming RFCOMM
// and recovery evidence is recorded. Other platforms report ErrUnsupported.
package bluetooth

import (
	"context"
	"errors"
)

// ErrUnsupported reports that the Bluetooth transport has no backend on this
// platform.
var ErrUnsupported = errors.New("bluetooth: transport not supported on this platform")

// ServiceUUID is the RFCOMM service advertised by KDE Connect.
const ServiceUUID = "185f3df4-3268-4e3f-9fca-d4d5059915bd"

// profileRegistrar owns the platform profile object and its registration. It is
// an interface so owner loss/return and registration retry can be tested
// without a live platform service.
type profileRegistrar interface {
	Export(*profile) error
	Register(context.Context) error
	Unregister(context.Context) error
	Unexport() error
	// WatchOwner reports true when the platform service has an owner and false
	// when it disappears. The cancel function must be idempotent.
	WatchOwner(context.Context) (<-chan bool, func(), error)
}

// platform is the OS Bluetooth backend. Dial starts a connection whose raw
// stream is delivered through the callback passed to newPlatform. Status reads
// the current controller power and OS-bonded device list on demand.
type platform interface {
	profileRegistrar
	Dial(ctx context.Context, address string) error
	Status(ctx context.Context) (Status, error)
	Close() error
}

// profile is the platform profile object exported to the OS. Its callback
// methods are implemented per platform.
type profile struct {
	manager *Manager
}
