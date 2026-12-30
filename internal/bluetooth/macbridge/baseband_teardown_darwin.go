//go:build darwin

package macbridge

import (
	"context"
	"fmt"
	"sync"

	"github.com/ebitengine/purego/objc"

	"github.com/bethropolis/kcd/internal/log"
)

// basebandDisconnectSelector is the disconnect-notification target method.
// IOBluetoothDevice documents two arguments: the notification and the device.
const basebandDisconnectSelector = "basebandDisconnected:device:"

// basebandTeardown tracks the one in-flight proactive teardown. It is the
// mechanism linkrefresh_darwin.go uses to close an inherited ACL link
// before a dial; it is not a retry or fallback path.
type basebandTeardown struct {
	mu           sync.Mutex
	wait         chan struct{}
	notification objc.ID
}

var activeTeardown basebandTeardown

// TeardownAddress closes the ACL link to the paired device at canonical and
// waits for the documented disconnect notification without polling.
// closeConnection is synchronous and runs on the run-loop thread, so ctx
// bounds the caller's wait, not the native call; the notification is
// unregistered if ctx expires first.
func (b *Bridge) TeardownAddress(ctx context.Context, canonical string) error {
	if _, err := CanonicalToDarwin(canonical, FormatColon); err != nil {
		return err
	}
	wait := make(chan struct{})
	activeTeardown.mu.Lock()
	if activeTeardown.wait != nil {
		activeTeardown.mu.Unlock()
		return fmt.Errorf("macbridge: baseband teardown already pending")
	}
	activeTeardown.wait = wait
	activeTeardown.mu.Unlock()

	defer func() {
		activeTeardown.mu.Lock()
		if activeTeardown.wait == wait {
			activeTeardown.wait = nil
		}
		notification := activeTeardown.notification
		activeTeardown.notification = 0
		activeTeardown.mu.Unlock()
		if notification != 0 {
			_ = b.loop.Post(func() {
				b.api.cache.sendVoid(notification, "unregister")
				b.api.cache.release(notification)
			})
		}
	}()

	finished := make(chan error, 1)
	go func() {
		var handlerErr error
		postErr := b.loop.PostWait(ctx, func() { handlerErr = b.startTeardown(canonical) })
		if postErr != nil {
			finished <- postErr
			return
		}
		finished <- handlerErr
	}()
	select {
	case err := <-finished:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-b.loop.Done():
		return ErrBridgeClosed
	}

	select {
	case <-wait:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-b.loop.Done():
		return ErrBridgeClosed
	}
}

// startTeardown registers for the disconnect notification and closes the
// link. It runs on the run-loop thread.
func (b *Bridge) startTeardown(canonical string) error {
	device, err := b.api.deviceWithAddress(canonical)
	if err != nil {
		return err
	}
	selector, err := b.api.cache.sel(basebandDisconnectSelector)
	if err != nil {
		return err
	}
	// Register before closing so a fast disconnect is not missed, and retain
	// the notification past the job's autorelease pool.
	notification := b.api.cache.sendID(device,
		"registerForDisconnectNotification:selector:", b.delegate, selector)
	if notification == 0 {
		return fmt.Errorf("%w: register disconnect notification", ErrCallbackUnavailable)
	}
	b.api.cache.retain(notification)
	activeTeardown.mu.Lock()
	activeTeardown.notification = notification
	activeTeardown.mu.Unlock()
	b.logger.Debug("macbridge: baseband teardown close start")
	status := b.api.cache.sendInt32(device, "closeConnection")
	b.logger.Debug("macbridge: baseband teardown close returned",
		log.String("status", iorReturnName(status)))
	if status != 0 {
		return fmt.Errorf("macbridge: closeConnection: %s", iorReturnName(status))
	}
	return nil
}

// handleBasebandDisconnected completes a teardown when the OS reports the
// device connection closed.
func (b *Bridge) handleBasebandDisconnected(notification, device objc.ID) {
	_ = device
	activeTeardown.mu.Lock()
	// Clear wait before closing: a duplicate disconnect callback racing
	// the waiter goroutine's cleanup must not close the same channel twice.
	wait := activeTeardown.wait
	activeTeardown.wait = nil
	registered := activeTeardown.notification
	activeTeardown.notification = 0
	activeTeardown.mu.Unlock()
	target := notification
	if target == 0 {
		target = registered
	}
	if target != 0 {
		b.api.cache.sendVoid(target, "unregister")
	}
	if registered != 0 {
		b.api.cache.release(registered)
	}
	if wait != nil {
		close(wait)
	}
}
