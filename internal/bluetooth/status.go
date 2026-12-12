package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/bethropolis/kcd/internal/log"
)

// PairedDevice is one OS-bonded Bluetooth device. Bonded is the OS-level
// pairing; it is separate from KDE Connect pairing.
type PairedDevice struct {
	Address   string
	Name      string
	Paired    bool
	Connected bool
	// LinkOwned reports whether this process opened the ACL link to the
	// device (or successfully dialled over it), as opposed to inheriting a
	// link opened by another client. Only backends that track link ownership
	// report it; it stays false elsewhere, including Linux.
	LinkOwned bool
}

// Status is a point-in-time view of the platform transport. Available reports
// whether the shared manager has a registered transport; PowerOn and Devices
// come from the measured platform state, never from config.
//
// LastDialError is the class of the most recent failed dial made through the
// manager, for example "timeout" or "not_paired". It is a class label only:
// never raw error text, which can embed peer addresses. It is empty when no
// dial has failed since the last successful one.
type Status struct {
	Backend       string
	Available     bool
	PowerOn       bool
	Devices       []PairedDevice
	LastDialError string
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
	lastDialError := m.lastDialError
	m.mu.Unlock()

	status := Status{Backend: Backend(), Available: available, LastDialError: lastDialError}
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

// ProbeStatus briefly opens the platform backend to read measured controller
// power and the OS-bonded device list, then closes it without registering a
// profile. It exists for doctor, which runs outside the daemon; unlike Probe
// it lists devices, which on macOS can surface a Bluetooth permission failure
// instead of a powered-controller pass.
func ProbeStatus(ctx context.Context, adapter string) (Status, error) {
	backend, err := newPlatform(adapter, log.Nop(), nil)
	if err != nil {
		return Status{Backend: Backend()}, err
	}
	defer func() { _ = backend.Close() }()
	status, err := backend.Status(ctx)
	status.Backend = Backend()
	return status, err
}

// ProbePower reports only whether the platform backend loads and the
// controller is powered. Unlike ProbeStatus it never lists devices, so on
// macOS it cannot trigger a Bluetooth permission prompt attributed to the
// short-lived doctor process instead of the daemon.
func ProbePower(ctx context.Context, adapter string) (Status, error) {
	err := Probe(ctx, adapter)
	return Status{Backend: Backend(), PowerOn: err == nil}, err
}

// recordDialError stores the class of err as the most recent dial failure so
// Status can report it without exposing wrapped error text.
func (m *Manager) recordDialError(err error) {
	m.recordDialErrorClass(dialErrorClass(err))
}

func (m *Manager) recordDialErrorClass(class string) {
	m.mu.Lock()
	m.lastDialError = class
	m.mu.Unlock()
}

// dialErrorClass maps a dial failure to a stable, address-free label. The
// manager is platform-neutral, so typed platform classes arrive through
// ClassifyDialError; the two wait-available causes are then separated by
// their sentinel messages because status consumers need to tell an OS-unbonded
// phone from a powered-off controller.
func dialErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, ErrUnsupported):
		return "unsupported"
	}
	switch ClassifyDialError(err) {
	case DialActionWaitAvailable:
		msg := err.Error()
		switch {
		case strings.Contains(msg, "not paired"):
			return "not_paired"
		case strings.Contains(msg, "powered off"):
			return "not_power_on"
		default:
			return "failed"
		}
	case DialActionRetryLinkRefresh:
		return "link_refresh"
	case DialActionRetryAmbiguousService:
		return "ambiguous_service"
	default:
		return "failed"
	}
}
