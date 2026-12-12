//go:build darwin

package macbridge

import (
	"context"
	"fmt"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

// linkRefreshTimeout bounds closing an inherited ACL link. The disconnect
// notification normally arrives within a second; the budget covers a slow
// controller without letting a dial hang.
const linkRefreshTimeout = 10 * time.Second

// refreshInheritedLink closes an ACL link that was already up when this
// bridge first dials canonical, so the dial then opens its own link.
//
// bluetoothd hands an ACL left by a previous client to the next client in a
// state where an L2CAP open (PSM 1) is accepted but its configuration never
// completes, so the first open times out. A standalone IOBluetooth client
// (docs/review/macos-bluetooth-transport/repro/l2capopen.m) shows the same
// hang and shows that closing the link and reopening it in the new client
// clears it, while opens inside one client's own link keep working. This runs
// only while this bridge does not own the link: a link it opened itself or
// delivered a successful dial on is reused untouched, and a failed dial clears
// ownership so a link the OS re-established meanwhile is checked again.
//
// It closes the device's link for every profile using it, at most once per
// availability generation per address (a power-on starts a new generation):
// re-tearing-down a link another client keeps re-raising would loop on the
// profile drop. A failure is returned, never retried here.
func (b *Bridge) refreshInheritedLink(ctx context.Context, canonical string) error {
	if b.linkConnected == nil || b.linkTeardown == nil {
		return nil
	}
	if b.linkIsOwned(canonical) {
		return nil
	}
	connected, err := b.linkConnected(ctx, canonical)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrLinkRefresh, err)
	}
	if connected {
		if !b.claimRefreshGeneration(canonical) {
			return fmt.Errorf("%w: link still inherited after this generation's refresh", ErrLinkRefresh)
		}
		b.logger.Debug("macbridge: closing inherited link before first dial",
			log.String("address", canonical))
		teardownCtx, cancel := context.WithTimeout(ctx, linkRefreshTimeout)
		defer cancel()
		if err := b.linkTeardown(teardownCtx, canonical); err != nil {
			return fmt.Errorf("%w: %v", ErrLinkRefresh, err)
		}
		// closeConnection can succeed while another client still holds the
		// link; report that now instead of hanging the SDP open.
		still, err := b.linkConnected(ctx, canonical)
		b.logger.Debug("macbridge: link state after teardown",
			log.String("address", canonical), log.Bool("connected", still))
		if err != nil {
			return fmt.Errorf("%w: %v", ErrLinkRefresh, err)
		}
		if still {
			return fmt.Errorf("%w: link still up after close", ErrLinkRefresh)
		}
	}
	return nil
}

// bumpAvailabilityGeneration starts a new generation in which an inherited
// link may be torn down again. Called on controller power-on.
func (b *Bridge) bumpAvailabilityGeneration() {
	b.mu.Lock()
	b.availabilityGen++
	b.mu.Unlock()
}

// claimRefreshGeneration consumes this generation's one inherited-link
// teardown for canonical and reports whether the caller may run it.
func (b *Bridge) claimRefreshGeneration(canonical string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refreshGen == nil {
		b.refreshGen = make(map[string]uint64)
	}
	if gen, seen := b.refreshGen[canonical]; seen && gen == b.availabilityGen {
		return false
	}
	b.refreshGen[canonical] = b.availabilityGen
	return true
}

// LinkOwned reports whether this bridge opened, or dialed over, the ACL link
// to canonical. Exported for status reporting; the dial path uses linkIsOwned.
func (b *Bridge) LinkOwned(canonical string) bool {
	return b.linkIsOwned(canonical)
}

// linkIsOwned reports whether this bridge opened, or dialed over, the link.
func (b *Bridge) linkIsOwned(canonical string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	// A controller power-off destroys every link, so no link seen afterwards
	// can be one handed over by an earlier Mac client. IOBluetooth also keeps
	// reporting a retained device as connected for a while after power-on,
	// and tearing that down only loops (seen on hardware: isConnected stayed
	// true across five refresh attempts).
	return b.powerCycled || b.linkOwned[canonical]
}

// clearAllLinkOwned forgets every address's link ownership. A controller
// power-off destroys all ACL links, so the next dial to any address must
// refresh an inherited link again instead of trusting state from before the
// cycle.
func (b *Bridge) clearAllLinkOwned() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.linkOwned = make(map[string]bool)
}

// setLinkOwned records whether this bridge opened, or successfully dialed
// over, the ACL link to canonical.
func (b *Bridge) setLinkOwned(canonical string, owned bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.linkOwned == nil {
		b.linkOwned = make(map[string]bool)
	}
	b.linkOwned[canonical] = owned
}

// deviceConnectedOnLoop reads the device's connection state on the run-loop
// thread, where IOBluetooth objects must be used.
func (b *Bridge) deviceConnectedOnLoop(ctx context.Context, canonical string) (bool, error) {
	var connected bool
	var lookupErr error
	if err := b.loop.PostWait(ctx, func() {
		device, err := b.api.deviceWithAddress(canonical)
		if err != nil {
			lookupErr = err
			return
		}
		connected = b.deviceIsConnected(device)
	}); err != nil {
		return false, err
	}
	return connected, lookupErr
}
