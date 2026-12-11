// Package bluetooth implements the KDE Connect Bluetooth transport over
// BlueZ's Profile1 API and the upstream multiplexing protocol v1.
package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/bethropolis/kcd/internal/log"
)

const (
	// ServiceUUID is the RFCOMM service advertised by KDE Connect.
	ServiceUUID = "185f3df4-3268-4e3f-9fca-d4d5059915bd"

	bluezService      = "org.bluez"
	profileManager    = "org.bluez.ProfileManager1"
	profileInterface  = "org.bluez.Profile1"
	deviceInterface   = "org.bluez.Device1"
	adapterInterface  = "org.bluez.Adapter1"
	objectManagerPath = dbus.ObjectPath("/")
)

// Probe checks that BlueZ is running and exposes a powered adapter. It does
// not register a profile or change adapter state.
func Probe(ctx context.Context, adapter string) error {
	bus, err := dbus.SystemBus()
	if err != nil {
		return fmt.Errorf("bluetooth: system bus: %w", err)
	}
	if !bus.SupportsUnixFDs() {
		return fmt.Errorf("bluetooth: system bus does not support Unix file descriptors")
	}
	var hasOwner bool
	obj := bus.Object("org.freedesktop.DBus", dbus.ObjectPath("/org/freedesktop/DBus"))
	if call := obj.CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, bluezService); call.Err == nil {
		_ = call.Store(&hasOwner)
	}
	if !hasOwner {
		return fmt.Errorf("bluetooth: BlueZ is not running")
	}
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	manager := bus.Object(bluezService, objectManagerPath)
	call := manager.CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil {
		return fmt.Errorf("bluetooth: list BlueZ objects: %w", call.Err)
	}
	if err := call.Store(&objects); err != nil {
		return fmt.Errorf("bluetooth: decode BlueZ objects: %w", err)
	}
	want := ""
	if strings.TrimSpace(adapter) != "" {
		want = "/org/bluez/" + strings.TrimSpace(adapter)
	}
	for path, ifaces := range objects {
		props := ifaces[adapterInterface]
		if props == nil {
			continue
		}
		if want != "" && string(path) != want {
			continue
		}
		if powered, ok := props["Powered"]; ok {
			if value, ok := powered.Value().(bool); ok && value {
				return nil
			}
		}
	}
	if want != "" {
		return fmt.Errorf("bluetooth: adapter %s is missing or powered off", strings.TrimSpace(adapter))
	}
	return fmt.Errorf("bluetooth: no powered adapter found")
}

// Link is one authenticated RFCOMM connection before or after the KDE
// Connect identity exchange.
type Link struct {
	Address  string
	Incoming bool
	Mux      *Mux
	// Conn is the default-channel stream used for KDE Connect packets.
	Conn    net.Conn
	Payload *PayloadLink

	opened    time.Time
	closeOnce sync.Once
	onClose   func()
}

// Close terminates the multiplexer and all channels.
func (l *Link) Close() error {
	var err error
	l.closeOnce.Do(func() {
		if l.Conn != nil {
			err = l.Conn.Close()
		} else if l.Mux != nil {
			err = l.Mux.Close()
		}
		// Mux.SetOnClose owns the callback; default-channel Close fires it.
	})
	return err
}

// Manager owns the BlueZ profile and active RFCOMM links.
type connectLockEntry struct {
	mu   sync.Mutex
	refs int
}

type Manager struct {
	bus     *dbus.Conn
	logger  log.Logger
	adapter string
	settle  time.Duration
	// payloadIdle bounds silence on mux payload channels; zero disables it.
	payloadIdle time.Duration
	handler     func(*Link)
	profile     *profile
	profPath    dbus.ObjectPath

	mu           sync.Mutex
	links        map[string]*Link
	pending      map[string]chan *Link
	abandoned    map[string]chan *Link
	connectLocks map[string]*connectLockEntry
	closed       bool
	// available reports whether the Profile1 object is registered. A
	// bluetoothd restart calls Release and leaves the manager alive but
	// unusable, so reconnect must fall back to LAN until it is registered.
	available bool
	done      chan struct{}
}

// NewManager connects to the system bus. Register must be called before use.
func NewManager(adapter string, settle, payloadIdle time.Duration, logger log.Logger) (*Manager, error) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, fmt.Errorf("bluetooth: system bus: %w", err)
	}
	if !bus.SupportsUnixFDs() {
		return nil, fmt.Errorf("bluetooth: system bus does not support Unix file descriptors")
	}
	if settle <= 0 {
		settle = 500 * time.Millisecond
	}
	return &Manager{
		bus:          bus,
		logger:       logger,
		adapter:      strings.TrimSpace(adapter),
		settle:       settle,
		payloadIdle:  payloadIdle,
		links:        make(map[string]*Link),
		pending:      make(map[string]chan *Link),
		abandoned:    make(map[string]chan *Link),
		connectLocks: make(map[string]*connectLockEntry),
		done:         make(chan struct{}),
		profPath:     dbus.ObjectPath(fmt.Sprintf("/org/kcd/Profile1/%d", os.Getpid())),
	}, nil
}

// SetHandler installs the callback for inbound links.
func (m *Manager) SetHandler(handler func(*Link)) {
	m.mu.Lock()
	m.handler = handler
	m.mu.Unlock()
}

// Register exports the Profile1 object and registers it with BlueZ. Omitting
// Role lets BlueZ use the same profile for incoming and outgoing RFCOMM.
const (
	registerProfileTimeout   = 10 * time.Second
	unregisterProfileTimeout = 5 * time.Second
)

func (m *Manager) Register(ctx context.Context) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, registerProfileTimeout)
		defer cancel()
	}
	m.profile = &profile{manager: m}
	if err := m.bus.Export(m.profile, m.profPath, profileInterface); err != nil {
		return fmt.Errorf("bluetooth: export profile: %w", err)
	}
	opts := map[string]dbus.Variant{
		"Name":                  dbus.MakeVariant("kcd"),
		"RequireAuthentication": dbus.MakeVariant(true),
		"AutoConnect":           dbus.MakeVariant(false),
	}
	obj := m.bus.Object(bluezService, dbus.ObjectPath("/org/bluez"))
	if call := obj.CallWithContext(ctx, profileManager+".RegisterProfile", 0, m.profPath, ServiceUUID, opts); call.Err != nil {
		_ = m.bus.Export(nil, m.profPath, profileInterface)
		return fmt.Errorf("bluetooth: register profile: %w", call.Err)
	}
	m.mu.Lock()
	m.available = !m.closed
	m.mu.Unlock()
	m.logger.Info("bluetooth: profile registered", log.String("service_uuid", ServiceUUID))
	return nil
}

// Available reports whether the BlueZ profile is currently registered.
func (m *Manager) Available() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.closed && m.available
}

// Close unregisters the profile and closes all links.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.available = false
	links := make([]*Link, 0, len(m.links))
	for _, link := range m.links {
		links = append(links, link)
	}
	pending := make([]chan *Link, 0, len(m.pending))
	for _, wait := range m.pending {
		pending = append(pending, wait)
	}
	m.links = make(map[string]*Link)
	m.pending = make(map[string]chan *Link)
	m.abandoned = make(map[string]chan *Link)
	close(m.done)
	m.mu.Unlock()

	for _, wait := range pending {
		select {
		case wait <- nil:
		default:
		}
	}
	for _, link := range links {
		_ = link.Close()
	}
	if m.profile != nil {
		obj := m.bus.Object(bluezService, dbus.ObjectPath("/org/bluez"))
		// Bounded: a wedged bluetoothd must not hang daemon shutdown.
		ctx, cancel := context.WithTimeout(context.Background(), unregisterProfileTimeout)
		_ = obj.CallWithContext(ctx, profileManager+".UnregisterProfile", 0, m.profPath).Err
		cancel()
		_ = m.bus.Export(nil, m.profPath, profileInterface)
	}
	return nil
}

// reregister retries profile registration after BlueZ releases it (for
// example a bluetoothd restart), until success or manager Close. Without
// it one bluetoothd restart disables Bluetooth until daemon restart.
func (m *Manager) reregister() {
	if m.bus == nil {
		return // test doubles construct Manager without a bus
	}
	delay := time.Second
	for {
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if closed {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), registerProfileTimeout)
		err := m.Register(ctx)
		cancel()
		if err == nil {
			return
		}
		m.logger.Debug("bluetooth: profile re-register failed, retrying", log.Error(err))
		select {
		case <-m.done:
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

// Connect opens a profile connection to a known BlueZ device and waits for
// the RFCOMM fd. The phone must already be paired and visible to BlueZ.
func (m *Manager) Connect(ctx context.Context, address string) (*Link, error) {
	address, err := NormalizeAddress(address)
	if err != nil {
		return nil, err
	}
	// BlueZ rejects overlapping ConnectProfile calls for the same device and
	// can leave a stale profile behind. Serialize manual and reconnect dials.
	releaseConnect := m.acquireConnectLock(address)
	defer releaseConnect()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, fmt.Errorf("bluetooth: manager closed")
	}
	if link := m.links[address]; link != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("bluetooth: device %s is already connected", address)
	}
	// A previous attempt timed out and is draining a late fd. A fresh attempt
	// supersedes that drain; whichever link arrives first satisfies it.
	delete(m.abandoned, address)
	if _, exists := m.pending[address]; exists {
		m.mu.Unlock()
		return nil, fmt.Errorf("bluetooth: connection to %s is already pending", address)
	}
	wait := make(chan *Link, 1)
	m.pending[address] = wait
	m.mu.Unlock()

	path, err := m.devicePath(ctx, address)
	if err != nil {
		m.removePending(address)
		return nil, err
	}
	obj := m.bus.Object(bluezService, path)
	call := obj.CallWithContext(ctx, deviceInterface+".ConnectProfile", 0, ServiceUUID)
	if call.Err != nil && alreadyConnectedError(call.Err) {
		// The previous profile can survive a dropped RFCOMM link in BlueZ.
		// Tear it down explicitly and retry once instead of surfacing a
		// misleading connection failure to the reconnect loop.
		m.logger.Debug("bluetooth: profile already connected, retrying",
			log.String("address", address))
		_ = obj.CallWithContext(ctx, deviceInterface+".DisconnectProfile", 0, ServiceUUID).Err
		timer := time.NewTimer(750 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			m.removePending(address)
			return nil, fmt.Errorf("bluetooth: wait for profile reset %s: %w", address, ctx.Err())
		case <-timer.C:
		}
		call = obj.CallWithContext(ctx, deviceInterface+".ConnectProfile", 0, ServiceUUID)
	}
	if call.Err != nil {
		m.removePending(address)
		return nil, fmt.Errorf("bluetooth: connect profile %s: %w", address, call.Err)
	}

	select {
	case link := <-wait:
		if link == nil {
			return nil, fmt.Errorf("bluetooth: connection to %s closed", address)
		}
		return link, nil
	case <-ctx.Done():
		m.mu.Lock()
		if m.pending[address] == wait {
			delete(m.pending, address)
			m.abandoned[address] = wait
		}
		m.mu.Unlock()
		go m.abandonPending(address, wait)
		return nil, fmt.Errorf("bluetooth: connect %s: %w", address, ctx.Err())
	}
}

// abandonPending drains a connection that completed after Connect gave up, so
// the late link is closed instead of leaking or being treated as inbound. It
// runs off the caller's goroutine: Connect's timeout must be immediate, and a
// fresh attempt may supersede this drain at any time.
func (m *Manager) abandonPending(address string, wait chan *Link) {
	select {
	case link := <-wait:
		if link != nil {
			_ = link.Close()
		}
	case <-m.done:
	case <-time.After(5 * time.Second):
	}
	m.mu.Lock()
	if m.abandoned[address] == wait {
		delete(m.abandoned, address)
	}
	m.mu.Unlock()
}

func (m *Manager) removePending(address string) {
	m.mu.Lock()
	delete(m.pending, address)
	m.mu.Unlock()
}

// acquireConnectLock serialises ConnectProfile calls per address. The last
// releaser removes the entry so a long-lived daemon does not retain one mutex
// for every Bluetooth address it has ever dialled.
func (m *Manager) acquireConnectLock(address string) func() {
	m.mu.Lock()
	entry := m.connectLocks[address]
	if entry == nil {
		entry = &connectLockEntry{}
		m.connectLocks[address] = entry
	}
	entry.refs++
	m.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		m.mu.Lock()
		entry.refs--
		if entry.refs == 0 && m.connectLocks[address] == entry {
			delete(m.connectLocks, address)
		}
		m.mu.Unlock()
	}
}

// alreadyConnectedError recognises the BlueZ strings emitted when an existing
// RFCOMM profile blocks ConnectProfile.
func alreadyConnectedError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "br-connection-already-connected") ||
		strings.Contains(message, "alreadyexists") ||
		strings.Contains(message, "already exists")
}

// deliver wraps an RFCOMM fd and either satisfies a pending Connect or hands
// an inbound link to the daemon.
func (m *Manager) deliver(device dbus.ObjectPath, fd dbus.UnixFD) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	address, err := m.addressForDevice(ctx, device)
	cancel()
	if err != nil {
		closeUnixFD(fd)
		m.logger.Warn("bluetooth: cannot resolve device address", log.String("device", string(device)), log.String("error", err.Error()))
		return
	}
	address, err = NormalizeAddress(address)
	if err != nil {
		closeUnixFD(fd)
		m.logger.Warn("bluetooth: invalid device address", log.String("device", string(device)), log.String("error", err.Error()))
		return
	}
	// Capture the owning attempt before the settle delay. If Connect times out
	// while we wait, this link belongs to its drain channel, not to a newer
	// attempt that may have started in the meantime.
	m.mu.Lock()
	pending := m.pending[address]
	abandoned := m.abandoned[address]
	closed := m.closed
	m.mu.Unlock()
	if closed {
		closeUnixFD(fd)
		return
	}

	if m.settle > 0 {
		timer := time.NewTimer(m.settle)
		select {
		case <-timer.C:
		case <-m.done:
			timer.Stop()
			closeUnixFD(fd)
			return
		}
	}

	raw := NewFDConn(uintptr(fd), address)
	if raw == nil {
		closeUnixFD(fd)
		m.logger.Warn("bluetooth: invalid RFCOMM file descriptor", log.String("address", address))
		return
	}
	link, err := m.newLink(address, raw, pending == nil && abandoned == nil)
	if err != nil {
		_ = raw.Close()
		m.logger.Warn("bluetooth: create link", log.String("address", address), log.String("error", err.Error()))
		return
	}

	deliverTo, old, handler, drop := m.routeLink(address, link, pending, abandoned)
	if drop {
		_ = link.Close()
		return
	}
	if old != nil {
		_ = old.Close()
		if deliverTo == nil {
			m.logger.Info("bluetooth: replaced stale link", log.String("address", address))
		}
	}
	if deliverTo != nil {
		select {
		case deliverTo <- link:
			return
		default:
			_ = link.Close()
			return
		}
	}
	if handler != nil {
		go handler(link)
	}
}

// routeLink installs a delivered link. pending and abandoned are the attempt
// captured before the settle delay. It returns the channel that should receive
// the link (nil for inbound), the link it replaced, the handler to call, and
// whether the link is a late delivery that must be dropped.
func (m *Manager) routeLink(address string, link *Link, pending, abandoned chan *Link) (deliverTo chan *Link, old *Link, handler func(*Link), drop bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, nil, nil, true
	}
	switch {
	case pending != nil && m.pending[address] == pending:
		delete(m.pending, address)
		deliverTo = pending
	case pending != nil && m.abandoned[address] == pending:
		// Late delivery for an attempt that already timed out. Hand it to the
		// drain channel only; installing it would evict the live link.
		return pending, nil, nil, false
	case pending != nil:
		// The attempt that owned this link is gone and no drain is waiting.
		// Do not hand a stale link to a newer Connect or treat it as inbound.
		return nil, nil, nil, true
	case abandoned != nil && m.abandoned[address] == abandoned:
		// Same rule for an abandoned attempt captured before the settle delay.
		return abandoned, nil, nil, false
	}
	old = m.links[address]
	m.links[address] = link
	handler = m.handler
	return deliverTo, old, handler, false
}

func (m *Manager) newLink(address string, raw net.Conn, incoming bool) (*Link, error) {
	mux := NewMux(raw)
	ch := mux.DefaultChannel()
	if ch == nil {
		_ = mux.Close()
		return nil, fmt.Errorf("bluetooth: default channel unavailable")
	}
	link := &Link{
		Address:  address,
		Incoming: incoming,
		Mux:      mux,
		Conn:     NewStreamConn(ch, Addr{}, Addr{Address: address}),
		opened:   time.Now(),
	}
	link.onClose = func() {
		m.mu.Lock()
		if m.links[address] == link {
			delete(m.links, address)
		}
		m.mu.Unlock()
		cause := link.Mux.Err()
		fields := []log.Field{
			log.String("address", address),
			log.Bool("incoming", incoming),
			log.Duration("lifetime", time.Since(link.opened)),
			log.Error(cause),
		}
		if cause == nil || errors.Is(cause, ErrMuxClosed) {
			m.logger.Debug("bluetooth: link closed", fields...)
		} else {
			m.logger.Warn("bluetooth: link closed", fields...)
		}
	}
	mux.SetOnClose(link.onClose)
	if err := mux.Err(); err != nil {
		return nil, fmt.Errorf("bluetooth: link failed during setup: %w", err)
	}
	link.Payload = newPayloadLink(mux, m.payloadIdle)
	return link, nil
}

func closeUnixFD(fd dbus.UnixFD) {
	file := os.NewFile(uintptr(fd), "rfcomm")
	if file != nil {
		_ = file.Close()
	}
}

func (m *Manager) addressForDevice(ctx context.Context, device dbus.ObjectPath) (string, error) {
	var value dbus.Variant
	obj := m.bus.Object(bluezService, device)
	if call := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, deviceInterface, "Address"); call.Err != nil {
		return "", call.Err
	} else if err := call.Store(&value); err != nil {
		return "", err
	}
	address, ok := value.Value().(string)
	if !ok {
		return "", fmt.Errorf("bluetooth: device address is not a string")
	}
	return address, nil
}

func (m *Manager) devicePath(ctx context.Context, address string) (dbus.ObjectPath, error) {
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	obj := m.bus.Object(bluezService, objectManagerPath)
	call := obj.CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil {
		return "", fmt.Errorf("bluetooth: list BlueZ objects: %w", call.Err)
	}
	if err := call.Store(&objects); err != nil {
		return "", fmt.Errorf("bluetooth: decode BlueZ objects: %w", err)
	}
	prefix := ""
	if m.adapter != "" {
		prefix = "/org/bluez/" + m.adapter
	}
	for path, ifaces := range objects {
		props := ifaces[deviceInterface]
		if props == nil {
			continue
		}
		if prefix != "" && !strings.HasPrefix(string(path), prefix+"/") {
			continue
		}
		v, ok := props["Address"]
		if !ok {
			continue
		}
		if got, ok := v.Value().(string); ok && strings.EqualFold(got, address) {
			return path, nil
		}
	}
	return "", fmt.Errorf("bluetooth: device %s is not known to BlueZ; pair it first", address)
}

// NormalizeAddress validates and canonicalizes a Bluetooth MAC address.
func NormalizeAddress(address string) (string, error) {
	hw, err := net.ParseMAC(strings.TrimSpace(address))
	if err != nil || len(hw) != 6 {
		return "", fmt.Errorf("bluetooth: invalid address %q", address)
	}
	parts := make([]string, 6)
	for i, b := range hw {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":"), nil
}
