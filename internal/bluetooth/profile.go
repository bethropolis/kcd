package bluetooth

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

// profile is the exported org.bluez.Profile1 object.
type profile struct {
	manager *Manager
}

// NewConnection is called by BlueZ after an incoming RFCOMM connection or a
// successful outgoing ConnectProfile. It must return immediately: the fd is
// owned by the handler goroutine once this method returns.
func (p *profile) NewConnection(device dbus.ObjectPath, fd dbus.UnixFD, _ map[string]dbus.Variant) *dbus.Error {
	go p.manager.deliver(device, fd)
	return nil
}

// RequestDisconnection closes the matching link.
func (p *profile) RequestDisconnection(device dbus.ObjectPath) *dbus.Error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	address, err := p.manager.addressForDevice(ctx, device)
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
func (p *profile) Release() {
	p.manager.mu.Lock()
	links := make([]*Link, 0, len(p.manager.links))
	for _, link := range p.manager.links {
		links = append(links, link)
	}
	pending := make([]chan *Link, 0, len(p.manager.pending))
	for _, wait := range p.manager.pending {
		pending = append(pending, wait)
	}
	p.manager.links = make(map[string]*Link)
	p.manager.pending = make(map[string]chan *Link)
	p.manager.available = false
	p.manager.mu.Unlock()
	for _, wait := range pending {
		select {
		case wait <- nil:
		default:
		}
	}
	for _, link := range links {
		_ = link.Close()
	}
	// BlueZ dropped the registration (e.g. bluetoothd restarted): try to
	// re-register with backoff instead of staying dead until daemon restart.
	go p.manager.reregister()
}
