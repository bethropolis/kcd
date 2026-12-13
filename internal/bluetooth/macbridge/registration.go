package macbridge

import "sync"

// Registration tracks the platform's published state. It is pure Go so the
// outgoing/incoming registration lifecycle is testable without IOBluetooth.
type Registration struct {
	mu         sync.Mutex
	registered bool
	incoming   bool
	closed     bool
}

// Register marks the transport registered. It is idempotent and fails after
// Close.
func (r *Registration) Register(incoming bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrBridgeClosed
	}
	r.registered = true
	r.incoming = incoming
	return nil
}

// Unregister marks the transport unregistered. It is idempotent.
func (r *Registration) Unregister() {
	r.mu.Lock()
	r.registered = false
	r.incoming = false
	r.mu.Unlock()
}

// Close permanently marks the registration closed.
func (r *Registration) Close() {
	r.mu.Lock()
	r.closed = true
	r.registered = false
	r.incoming = false
	r.mu.Unlock()
}

// Registered reports whether the transport is currently registered.
func (r *Registration) Registered() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.registered
}

// Incoming reports whether the incoming service is published.
func (r *Registration) Incoming() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.incoming
}
