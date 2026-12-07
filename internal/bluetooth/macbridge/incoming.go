package macbridge

import (
	"fmt"
	"sync"
)

// AdmitIncoming applies the incoming trust gate to a raw macOS address. It
// normalizes the address before the bond decision and never returns a usable
// address for a closed backend or an unbonded peer.
func AdmitIncoming(rawAddress string, bonded, closed bool) (string, error) {
	if closed {
		return "", ErrBridgeClosed
	}
	if rawAddress == "" {
		return "", ErrIncomingNoDevice
	}
	address, err := DarwinToCanonical(rawAddress)
	if err != nil {
		return "", fmt.Errorf("%w: invalid address %q", ErrIncomingNoDevice, rawAddress)
	}
	if !bonded {
		return "", fmt.Errorf("%w %s", ErrIncomingUnbonded, address)
	}
	return address, nil
}

// ClaimResult reports how an address claim was resolved.
type ClaimResult int

const (
	// ClaimAccepted means the caller owns the address.
	ClaimAccepted ClaimResult = iota
	// ClaimSameChannel means the same channel was already recorded.
	ClaimSameChannel
	// ClaimSuperseded means another channel owns the address.
	ClaimSuperseded
)

// AddressClaims tracks the winning channel per canonical address. It is pure
// Go so simultaneous dials and duplicate notifications are testable without
// IOBluetooth.
type AddressClaims struct {
	mu    sync.Mutex
	live  map[string]uintptr
	close bool
}

// NewAddressClaims returns an empty claim registry.
func NewAddressClaims() *AddressClaims {
	return &AddressClaims{live: make(map[string]uintptr)}
}

// Claim records id for address. The winner is never replaced by a later
// channel until it releases the address.
func (c *AddressClaims) Claim(address string, id uintptr) ClaimResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.close {
		return ClaimSuperseded
	}
	winner, ok := c.live[address]
	switch {
	case ok && winner == id:
		return ClaimSameChannel
	case ok:
		return ClaimSuperseded
	default:
		c.live[address] = id
		return ClaimAccepted
	}
}

// Release removes id from address only when it is still the winner. A losing
// channel closing later must not evict the winner.
func (c *AddressClaims) Release(address string, id uintptr) {
	c.mu.Lock()
	if winner, ok := c.live[address]; ok && winner == id {
		delete(c.live, address)
	}
	c.mu.Unlock()
}

// Live reports the winning channel for address.
func (c *AddressClaims) Live(address string) (uintptr, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, ok := c.live[address]
	return id, ok
}

// Close drops every claim and makes future claims fail closed.
func (c *AddressClaims) Close() {
	c.mu.Lock()
	c.close = true
	c.live = make(map[string]uintptr)
	c.mu.Unlock()
}
