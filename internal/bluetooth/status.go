package bluetooth

import (
	"context"
	"fmt"
	"sort"
)

// PairedDevice is one OS-bonded Bluetooth device. Bonded is the OS-level
// pairing; it is separate from KDE Connect pairing.
type PairedDevice struct {
	Address   string
	Name      string
	Paired    bool
	Connected bool
}

// Status is a point-in-time view of the platform transport. Available reports
// whether the shared manager has a registered transport; PowerOn and Devices
// come from the measured platform state, never from config.
type Status struct {
	Backend   string
	Available bool
	PowerOn   bool
	Devices   []PairedDevice
}

// Status returns the current transport state from the platform backend. It is
// an on-demand read and does not start a watcher, scan, or timer.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{Backend: Backend()}, err
	}
	m.mu.Lock()
	backend := m.platform
	available := m.available && !m.closed
	closed := m.closed
	m.mu.Unlock()

	status := Status{Backend: Backend(), Available: available}
	if closed {
		return status, fmt.Errorf("bluetooth: manager closed")
	}
	if backend == nil {
		return status, fmt.Errorf("%w: no platform backend", ErrUnsupported)
	}
	measured, err := backend.Status(ctx)
	status.PowerOn = measured.PowerOn
	status.Devices = measured.Devices
	sort.Slice(status.Devices, func(i, j int) bool {
		return status.Devices[i].Address < status.Devices[j].Address
	})
	if err != nil {
		return status, err
	}
	return status, nil
}

// PairedDevices returns the OS-bonded devices visible to the platform backend.
// A KCD-paired device whose OS bond was removed is not included.
func (m *Manager) PairedDevices(ctx context.Context) ([]PairedDevice, error) {
	status, err := m.Status(ctx)
	if err != nil {
		return nil, err
	}
	return status.Devices, nil
}
