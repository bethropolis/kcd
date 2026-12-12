//go:build darwin

package macbridge

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego/objc"

	"github.com/bethropolis/kcd/internal/log"
)

// Power notification names. The MacOSX27.2 SDK declares
// IOBluetoothHostControllerPoweredOnNotification and
// IOBluetoothHostControllerPoweredOffNotification in
// IOBluetooth/objc/IOBluetoothHostController.h; their runtime values are the
// literals below (read back from the externs on hardware, 2026-12-12). The
// SDK header does not name the delivery centre: a hardware probe that cycle
// the radio with blueutil received both transitions on the in-process
// NSNotificationCenter default centre and none on
// NSDistributedNotificationCenter, and only while an
// [IOBluetoothHostController defaultController] instance was retained. The
// bridge therefore retains one controller for the life of each registration.
// Delivery was also verified end to end through WatchPowerTransitions in the
// daemon's main-run-loop configuration; on a dedicated non-main run loop no
// delivery was observed within 90 s, so the daemon's main-loop pumping (done
// whenever Bluetooth is enabled) is part of the contract.
const (
	powerOnNotificationName  = "IOBluetoothHostControllerPoweredOnNotification"
	powerOffNotificationName = "IOBluetoothHostControllerPoweredOffNotification"
	// powerChangedSelector is the delegate method NSNotificationCenter calls
	// with the NSNotification for both names.
	powerChangedSelector = "powerStateChanged:"
)

// powerHub is the bridge-wide power state and subscriber set. Registration of
// the Objective-C observers is reference-counted by subscribers: the first
// subscription registers, the last cancellation unregisters, and Bridge.Close
// force-stops a live registration.
type powerHub struct {
	mu      sync.Mutex
	powered atomic.Bool
	known   atomic.Bool
	subs    map[chan PowerEvent]struct{}
	started bool
	regging bool
	regDone chan struct{}
	unreg   func()
}

func newPowerHub() *powerHub {
	return &powerHub{subs: make(map[chan PowerEvent]struct{})}
}

func (b *Bridge) ensurePowerHub() *powerHub {
	if hub := b.power.Load(); hub != nil {
		return hub
	}
	hub := newPowerHub()
	if b.power.CompareAndSwap(nil, hub) {
		return hub
	}
	return b.power.Load()
}

// currentPowerHub returns the hub without creating one, for hot checks on the
// dial path. A nil hub means power transitions were never requested.
func (b *Bridge) currentPowerHub() *powerHub { return b.power.Load() }

// powerLossErr reports ErrNotPowerOn when a registered power watch has
// measured the controller off. An unregistered watch makes no claim, so dials
// keep their existing behaviour until someone subscribes.
func (b *Bridge) powerLossErr() error {
	hub := b.currentPowerHub()
	if hub == nil {
		return nil
	}
	hub.mu.Lock()
	started, known := hub.started, hub.known.Load()
	hub.mu.Unlock()
	if started && known && !hub.powered.Load() {
		return ErrNotPowerOn
	}
	return nil
}

// seedPowerFromController records the measured controller state the first time
// a subscription needs a starting point. Push notifications after that are
// authoritative; the framework replays the current state when observers are
// added, and handlePowerTransition deduplicates it against this seed.
func (b *Bridge) seedPowerFromController(ctx context.Context) error {
	hub := b.ensurePowerHub()
	hub.mu.Lock()
	known := hub.known.Load()
	hub.mu.Unlock()
	if known {
		return nil
	}
	powered, err := b.PowerState(ctx)
	if err != nil {
		return err
	}
	hub.mu.Lock()
	if !hub.known.Load() {
		hub.powered.Store(powered)
		hub.known.Store(true)
	}
	hub.mu.Unlock()
	return nil
}

// ensurePowerWatch registers the native observers once, on the bridge run-loop
// thread. Concurrent subscribers wait for the in-flight registration instead
// of registering twice.
func (b *Bridge) ensurePowerWatch(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.loop == nil {
		return ErrBridgeClosed
	}
	hub := b.ensurePowerHub()
	for {
		hub.mu.Lock()
		if hub.started {
			hub.mu.Unlock()
			return nil
		}
		if hub.regging {
			done := hub.regDone
			hub.mu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		hub.regging = true
		done := make(chan struct{})
		hub.regDone = done
		hub.mu.Unlock()

		var unreg func()
		var regErr error
		postErr := b.loop.PostWait(ctx, func() {
			unreg, regErr = b.registerPowerObservers()
		})

		hub.mu.Lock()
		hub.regging = false
		close(done)
		if postErr == nil && regErr == nil {
			hub.started = true
			hub.unreg = unreg
		}
		hub.mu.Unlock()
		if postErr != nil {
			return postErr
		}
		if regErr != nil {
			return regErr
		}
		return nil
	}
}

// registerPowerObservers runs on the run-loop thread (or the test seam). The
// returned function removes the observers and releases every retained object;
// it is idempotent by construction because the hub clears it before calling.
func (b *Bridge) registerPowerObservers() (func(), error) {
	if b.powerRegister != nil {
		return b.powerRegister()
	}
	return b.registerPowerObserversNative()
}

func (b *Bridge) registerPowerObserversNative() (func(), error) {
	if b.api == nil {
		return nil, fmt.Errorf("%w: runtime API unavailable", ErrCallbackUnavailable)
	}
	cache := &b.api.cache
	centerClass, err := cache.class("NSNotificationCenter")
	if err != nil {
		return nil, err
	}
	center := cache.sendID(objc.ID(centerClass), "defaultCenter")
	if center == 0 {
		return nil, fmt.Errorf("%w: NSNotificationCenter defaultCenter is nil", ErrCallbackUnavailable)
	}
	controllerClass, err := cache.class("IOBluetoothHostController")
	if err != nil {
		return nil, err
	}
	controller := cache.sendID(objc.ID(controllerClass), "defaultController")
	if controller == 0 {
		return nil, fmt.Errorf("%w: IOBluetoothHostController defaultController is nil", ErrCallbackUnavailable)
	}
	// The controller must stay alive for the registration's life: without a
	// retained controller the framework never subscribes in-process and the
	// notifications are never posted (hardware probe, 2026-12-12).
	cache.retain(controller)

	changedSel, err := cache.sel(powerChangedSelector)
	if err != nil {
		cache.release(controller)
		return nil, err
	}
	addSel, err := cache.sel("addObserver:selector:name:object:")
	if err != nil {
		cache.release(controller)
		return nil, err
	}
	names := make([]objc.ID, 0, 2)
	releaseNames := func() {
		for _, name := range names {
			cache.release(name)
		}
	}
	for _, literal := range []string{powerOnNotificationName, powerOffNotificationName} {
		name, err := cache.nsString(literal)
		if err != nil {
			releaseNames()
			cache.release(controller)
			return nil, err
		}
		cache.retain(name)
		names = append(names, name)
		// A nil queue delivers synchronously on the posting thread;
		// postPowerTransition re-posts the handling onto b.loop.
		objc.Send[objc.ID](center, addSel, b.delegate, changedSel, name, objc.ID(0))
	}
	unregister := func() {
		if removeSel, err := cache.sel("removeObserver:name:object:"); err == nil {
			for _, name := range names {
				objc.Send[objc.ID](center, removeSel, b.delegate, name, objc.ID(0))
			}
		}
		releaseNames()
		cache.release(controller)
	}
	return unregister, nil
}

// stopPowerWatch unregisters a live registration. Bridge.Close calls it on
// the loop thread while the loop lives and again before releasing the
// delegate, so the notification centre never calls into a released delegate.
func (b *Bridge) stopPowerWatch() {
	hub := b.currentPowerHub()
	if hub == nil {
		return
	}
	hub.mu.Lock()
	if !hub.started {
		hub.mu.Unlock()
		return
	}
	hub.started = false
	unreg := hub.unreg
	hub.unreg = nil
	hub.mu.Unlock()
	if unreg != nil {
		unreg()
	}
}

// unsubscribePower drops one subscriber and unregisters when the last one
// leaves. NSNotificationCenter removal is thread-safe, so the unregister runs
// inline instead of as a queued loop job that could remove a newer
// registration made by a racing subscription.
func (b *Bridge) unsubscribePower(hub *powerHub, events chan PowerEvent) {
	hub.mu.Lock()
	delete(hub.subs, events)
	last := len(hub.subs) == 0 && hub.started
	var unreg func()
	if last {
		hub.started = false
		unreg = hub.unreg
		hub.unreg = nil
	}
	hub.mu.Unlock()
	if unreg != nil {
		unreg()
	}
}

// postPowerTransition moves a native notification onto the bridge run loop,
// the same thread every other IOBluetooth callback is handled on.
func (b *Bridge) postPowerTransition(powered bool) {
	if b.loop == nil {
		b.handlePowerTransition(powered)
		return
	}
	if err := b.loop.Post(func() { b.handlePowerTransition(powered) }); err != nil {
		b.logger.Debug("macbridge: power transition dropped", log.Error(err))
	}
}

// handlePowerTransition applies one controller power change. It runs on the
// loop thread. Duplicate reports (the framework replays current state to new
// observers, and both a seed and a replay can agree) are dropped by the known
// state check, which is also what makes the initial event exactly-once.
func (b *Bridge) handlePowerTransition(powered bool) {
	hub := b.ensurePowerHub()
	hub.mu.Lock()
	if hub.known.Load() && hub.powered.Load() == powered {
		hub.mu.Unlock()
		return
	}
	hub.powered.Store(powered)
	hub.known.Store(true)
	subs := make([]chan PowerEvent, 0, len(hub.subs))
	for ch := range hub.subs {
		subs = append(subs, ch)
	}
	hub.mu.Unlock()

	if !powered {
		b.mu.Lock()
		b.powerCycled = true
		b.mu.Unlock()
		b.clearAllLinkOwned()
		b.failDialsForPowerLoss()
	} else {
		b.bumpAvailabilityGeneration()
	}
	event := PowerEvent{Kind: PowerUp, Reason: "power"}
	if !powered {
		event.Kind = PowerDown
	}
	for _, ch := range subs {
		select {
		case ch <- event:
		default:
			// A slow subscriber must not stall the loop thread; watch
			// channels are buffered and consumed by a dedicated goroutine.
			b.logger.Debug("macbridge: power event dropped for slow subscriber")
		}
	}
	b.logger.Debug("macbridge: controller power changed", log.Bool("powered", powered))
}

// failDialsForPowerLoss fails the in-flight SDP exchange, the pending RFCOMM
// open waiting on the SDP close, and the RFCOMM open itself with
// ErrNotPowerOn. It runs on the loop thread, next to the native closes.
func (b *Bridge) failDialsForPowerLoss() {
	b.mu.Lock()
	sdpDial := b.sdpDial
	openDial := b.openDial
	pending := b.sdpPendingOpen
	sdpChannelID := uintptr(b.sdpChannel)
	b.mu.Unlock()

	if pending != nil {
		b.mu.Lock()
		if b.sdpPendingOpen == pending {
			b.sdpPendingOpen = nil
			b.sdpPendingID = 0
			b.sdpPendingChannel = 0
		}
		b.mu.Unlock()
		b.finishDial(pending, nil, ErrNotPowerOn)
	}
	if sdpDial != nil {
		b.failSDP(sdpDial, ErrNotPowerOn)
		// The radio is off, so the SDP close callback may never arrive.
		// Drop its close-wait registration (closing the wait so any waiter
		// wakes) instead of letting it block the next dial until its
		// context expires. The channel retain is left for the callback or
		// Bridge.Close to release: releasing it here and again in
		// handleL2CAPClosed would double-release.
		b.mu.Lock()
		wait := b.closing[sdpChannelID]
		delete(b.closing, sdpChannelID)
		delete(b.closingAddr, sdpChannelID)
		b.mu.Unlock()
		if wait != nil {
			close(wait)
		}
	}
	if openDial != nil && openDial != sdpDial && openDial != pending {
		b.closeDialChannel(openDial)
		b.finishDial(openDial, nil, ErrNotPowerOn)
	}
}

func (b *Bridge) loopDoneChan() <-chan struct{} {
	if b.loop == nil {
		return nil
	}
	return b.loop.Done()
}

// subscribePower registers the native watch on first use, seeds the current
// state, and returns a channel that starts with that state and then carries
// every deduplicated transition. The dispatch goroutine is the only sender
// that also closes the channel; it exits on ctx, cancel, or loop loss.
func (b *Bridge) subscribePower(ctx context.Context, includeBridgeLoss bool) (<-chan PowerEvent, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if b.closed.Load() {
		return nil, nil, ErrBridgeClosed
	}
	if err := b.ensurePowerWatch(ctx); err != nil {
		return nil, nil, err
	}
	if err := b.seedPowerFromController(ctx); err != nil {
		b.stopPowerWatchIfUnused()
		return nil, nil, err
	}
	hub := b.ensurePowerHub()
	events := make(chan PowerEvent, 4)
	initial := PowerEvent{Kind: PowerUp, Reason: "power"}
	if !hub.powered.Load() {
		initial.Kind = PowerDown
	}
	// Seed and subscribe under one lock so no transition can overtake the
	// initial event in this subscriber's channel.
	hub.mu.Lock()
	events <- initial
	hub.subs[events] = struct{}{}
	hub.mu.Unlock()

	done := make(chan struct{})
	var once sync.Once
	cancel := func() { once.Do(func() { close(done) }) }
	loopDone := b.loopDoneChan()
	go func() {
		defer close(events)
		defer b.unsubscribePower(hub, events)
		select {
		case <-ctx.Done():
		case <-done:
		case <-loopDone:
			if includeBridgeLoss {
				select {
				case events <- PowerEvent{Kind: PowerDown, Reason: "bridge"}:
				case <-ctx.Done():
				case <-done:
				}
			}
		}
	}()
	return events, cancel, nil
}

// stopPowerWatchIfUnused unregisters when a failed subscription left the
// bridge with a live registration and no subscribers.
func (b *Bridge) stopPowerWatchIfUnused() {
	hub := b.currentPowerHub()
	if hub == nil {
		return
	}
	hub.mu.Lock()
	unused := hub.started && len(hub.subs) == 0 && !hub.regging
	hub.mu.Unlock()
	if unused {
		b.stopPowerWatch()
	}
}

// WatchPower emits the measured controller state first, then every verified
// power transition, and finally a bridge-loss PowerDown if the run loop
// stops. It never polls.
func (b *Bridge) WatchPower(ctx context.Context) (<-chan PowerEvent, func(), error) {
	return b.subscribePower(ctx, true)
}

// WatchPowerTransitions emits the current state first and then every power
// transition, without the bridge-loss event. The source is the
// IOBluetoothHostController powered-on/off notifications delivered on the
// in-process NSNotificationCenter while a defaultController is retained
// (verified on hardware; see lifecycle.go), re-posted onto the bridge run
// loop before handling.
func (b *Bridge) WatchPowerTransitions(ctx context.Context) (<-chan PowerEvent, func(), error) {
	if err := PowerTransitionSupport(); err != nil {
		return nil, nil, err
	}
	return b.subscribePower(ctx, false)
}
