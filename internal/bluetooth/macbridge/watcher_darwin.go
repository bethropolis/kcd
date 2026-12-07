//go:build darwin

package macbridge

import (
	"context"
	"fmt"
	"sync"
)

// WatchPower emits the measured controller state once, then keeps the channel
// open until cancellation or bridge shutdown. It never polls. Sleep/wake and
// power-toggle notifications are not fabricated: WatchPowerTransitions returns
// a typed error until a native source is verified.
func (b *Bridge) WatchPower(ctx context.Context) (<-chan PowerEvent, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if b.closed.Load() {
		return nil, nil, ErrBridgeClosed
	}
	powered, err := b.PowerState(ctx)
	if err != nil {
		return nil, nil, err
	}
	initial := PowerEvent{Kind: PowerUp, Reason: "power"}
	if !powered {
		initial.Kind = PowerDown
	}
	// Buffer both the initial state and a later bridge-loss event so a slow
	// consumer cannot block the watcher goroutine or leak it.
	events := make(chan PowerEvent, 2)
	done := make(chan struct{})
	var once sync.Once
	cancel := func() { once.Do(func() { close(done) }) }
	go func() {
		defer close(events)
		select {
		case events <- initial:
		case <-ctx.Done():
			return
		case <-done:
			return
		}
		select {
		case <-ctx.Done():
		case <-done:
		case <-b.Done():
			// The run loop is an observable lifecycle loss even when the
			// controller power source is unavailable.
			select {
			case events <- PowerEvent{Kind: PowerDown, Reason: "bridge"}:
			case <-done:
			}
		}
	}()
	return events, cancel, nil
}

// WatchPowerTransitions returns a typed error because no reliable non-polling
// source for controller power and system sleep/wake has been verified. Wiring a
// candidate source here must attach it to the dedicated bridge run loop; a
// timer, ticker, or repeated power probe is not an acceptable substitute.
func (b *Bridge) WatchPowerTransitions(ctx context.Context) (<-chan PowerEvent, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if b.closed.Load() {
		return nil, nil, ErrBridgeClosed
	}
	if err := PowerTransitionSupport(); err != nil {
		return nil, nil, fmt.Errorf("%w: candidate sources are IOKit system power, NSWorkspace sleep/wake, and IOBluetooth controller notifications", err)
	}
	// PowerTransitionsSupported is false until native evidence exists, so this
	// branch is unreachable today. A verified implementation must post native
	// notifications onto b.loop rather than returning a polled channel.
	return nil, nil, fmt.Errorf("%w: no transition source is wired", ErrPowerWatchUnsupported)
}
