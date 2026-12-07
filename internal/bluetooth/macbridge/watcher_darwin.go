//go:build darwin

package macbridge

import (
	"context"
	"fmt"
)

// PowerEventKind classifies a lifecycle transition.
type PowerEventKind int

const (
	// PowerDown means the controller powered off, was lost, or sleep began.
	PowerDown PowerEventKind = iota
	// PowerUp means the controller powered on or the platform service returned.
	PowerUp
	// PowerWake means the system reported a wake without a matching sleep.
	PowerWake
)

// PowerEvent is one lifecycle transition from the platform.
type PowerEvent struct {
	Kind   PowerEventKind
	Reason string
}

// WatchPower is the non-polling lifecycle seam for controller power and system
// sleep/wake. Candidate sources are IORegisterForSystemPower with
// IONotificationPortGetRunLoopSource attached to the bridge run loop, an
// IOBluetooth controller-power notification, or NSWorkspace sleep/wake
// notifications. None has been verified in the daemon launch context, so this
// returns a typed error instead of arming a timer or inventing events.
func (b *Bridge) WatchPower(ctx context.Context) (<-chan PowerEvent, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if b.closed.Load() {
		return nil, nil, ErrBridgeClosed
	}
	return nil, nil, fmt.Errorf("%w: macOS controller power and sleep/wake notifications are unverified", ErrCallbackUnavailable)
}
