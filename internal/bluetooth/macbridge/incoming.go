package macbridge

import (
	"fmt"
	"sync"
)

// IncomingSupportVerified records whether native evidence has proven that the
// incoming notification exposes a usable address, that the bond check precedes
// the first data callback, and that the SDP dictionary shape is accepted by
// macOS. Until that evidence exists the backend stays outgoing-only and
// EnableIncoming fails closed instead of publishing a guessed service record.
const IncomingSupportVerified = false

// incomingGate reports whether the incoming path may publish. It is split out
// so the fail-closed policy is testable without IOBluetooth.
func incomingGate(verified bool) error {
	if verified {
		return nil
	}
	return fmt.Errorf("%w: bond-before-data ordering and SDP dictionary shape are unconfirmed", ErrIncomingUnverified)
}

// AdmitIncoming applies the incoming trust gate to a raw macOS address. It
// normalizes the address before the bond decision and never returns a usable
// address for a closed backend or an unbonded peer.
func AdmitIncoming(rawAddress string, bonded, closed bool) (string, error) {
	if closed {
		return "", ErrBridgeClosed
	}
	address, err := admitIncomingAddress(rawAddress)
	if err != nil {
		return "", err
	}
	if !bonded {
		return "", fmt.Errorf("%w %s", ErrIncomingUnbonded, address)
	}
	return address, nil
}

func admitIncomingAddress(rawAddress string) (string, error) {
	if rawAddress == "" {
		return "", ErrIncomingNoDevice
	}
	address, err := DarwinToCanonical(rawAddress)
	if err != nil {
		return "", fmt.Errorf("%w: invalid address %q", ErrIncomingNoDevice, rawAddress)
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

// IncomingFlow describes the native operations needed to gate one incoming
// RFCOMM channel. Tests supply fakes to assert the order without IOBluetooth.
type IncomingFlow struct {
	ChannelID uintptr
	Closed    func() bool
	Device    func() uintptr
	Address   func(device uintptr) (string, error)
	Bonded    func(device uintptr) bool
	Claim     func(address string, id uintptr) ClaimResult
	Release   func(address string, id uintptr)
	MTU       func() (int, error)
	Accept    func(address string, device uintptr, mtu int) error
	Close     func()
}

// RunIncomingFlow applies the incoming trust gate: closed, device, address
// normalization, OS bond, duplicate claim, MTU, then Accept. Accept is the only
// step allowed to attach the data delegate or start delivery, so an unbonded or
// duplicate sender can never reach a data callback.
func RunIncomingFlow(flow IncomingFlow) (string, error) {
	if flow.Closed == nil || flow.Device == nil || flow.Address == nil || flow.Bonded == nil ||
		flow.Claim == nil || flow.Release == nil || flow.MTU == nil || flow.Accept == nil || flow.Close == nil {
		return "", fmt.Errorf("macbridge: incomplete incoming flow")
	}
	if flow.Closed() {
		flow.Close()
		return "", ErrBridgeClosed
	}
	device := flow.Device()
	if device == 0 {
		flow.Close()
		return "", ErrIncomingNoDevice
	}
	rawAddress, err := flow.Address(device)
	if err != nil {
		flow.Close()
		return "", err
	}
	address, err := admitIncomingAddress(rawAddress)
	if err != nil {
		flow.Close()
		return "", err
	}
	if !flow.Bonded(device) {
		flow.Close()
		return "", fmt.Errorf("%w %s", ErrIncomingUnbonded, address)
	}
	switch flow.Claim(address, flow.ChannelID) {
	case ClaimSameChannel:
		// A duplicated notification for the winning channel must not close the
		// live link, attach a second delegate, or deliver a second connection.
		return address, nil
	case ClaimSuperseded:
		flow.Close()
		return "", fmt.Errorf("%w: %s", ErrIncomingDuplicate, address)
	}
	mtu, err := flow.MTU()
	if err != nil {
		flow.Release(address, flow.ChannelID)
		flow.Close()
		return "", err
	}
	if err := flow.Accept(address, device, mtu); err != nil {
		flow.Release(address, flow.ChannelID)
		flow.Close()
		return "", err
	}
	return address, nil
}
