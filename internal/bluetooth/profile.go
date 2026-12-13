//go:build linux

package bluetooth

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/bethropolis/kcd/internal/log"
)

// NewConnection is called by BlueZ after an incoming RFCOMM connection or a
// successful outgoing ConnectProfile. It must return immediately: the fd is
// owned by the handler goroutine once this method returns.
func (p *profile) NewConnection(device dbus.ObjectPath, fd dbus.UnixFD, _ map[string]dbus.Variant) *dbus.Error {
	go p.dispatch(device, fd)
	return nil
}

// dispatch resolves the peer address and hands the raw stream to the shared
// manager. Profile1 does not say which direction triggered NewConnection, so
// report inbound and let the manager demote the link when a dial owns it.
func (p *profile) dispatch(device dbus.ObjectPath, fd dbus.UnixFD) {
	backend, ok := p.manager.platform.(*bluezPlatform)
	if !ok {
		closeUnixFD(fd)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	address, err := backend.addressForDevice(ctx, device)
	cancel()
	if err != nil {
		closeUnixFD(fd)
		p.manager.logger.Warn("bluetooth: cannot resolve device address", log.String("device", string(device)), log.String("error", err.Error()))
		return
	}
	address, err = NormalizeAddress(address)
	if err != nil {
		closeUnixFD(fd)
		p.manager.logger.Warn("bluetooth: invalid device address", log.String("device", string(device)), log.String("error", err.Error()))
		return
	}
	raw := NewFDConn(uintptr(fd), address)
	if raw == nil {
		closeUnixFD(fd)
		p.manager.logger.Warn("bluetooth: invalid RFCOMM file descriptor", log.String("address", address))
		return
	}
	if backend.deliver == nil {
		_ = raw.Close()
		return
	}
	backend.deliver(address, raw, true)
}

// RequestDisconnection closes the matching link.
func (p *profile) RequestDisconnection(device dbus.ObjectPath) *dbus.Error {
	backend, ok := p.manager.platform.(*bluezPlatform)
	if !ok {
		return dbus.MakeFailedError(ErrUnsupported)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	address, err := backend.addressForDevice(ctx, device)
	if err != nil {
		return dbus.MakeFailedError(err)
	}
	address, err = NormalizeAddress(address)
	if err != nil {
		return dbus.MakeFailedError(err)
	}
	p.manager.mu.Lock()
	link := p.manager.links[address]
	delete(p.manager.links, address)
	p.manager.mu.Unlock()
	if link != nil {
		_ = link.Close()
	}
	return nil
}

// Release is called when BlueZ removes the profile. Do not call
// UnregisterProfile here: BlueZ is already tearing the registration down.
// Re-registration is scheduled as well as handled as owner loss: it must
// not depend solely on the owner watcher, whose start can fail transiently
// and is never retried.
func (p *profile) Release() {
	p.manager.handleOwnerLoss()
	p.manager.scheduleReregister()
}
