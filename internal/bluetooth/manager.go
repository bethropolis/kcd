package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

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

type connectLockEntry struct {
	mu   sync.Mutex
	refs int
}

// Manager owns the platform profile and active RFCOMM links.
type Manager struct {
	logger log.Logger
	settle time.Duration
	// payloadIdle bounds silence on mux payload channels; zero disables it.
	payloadIdle time.Duration
	handler     func(*Link)
	profile     *profile
	platform    platform
	// availabilityHandler observes registered/unregistered transitions. It is
	// called without the manager lock so it may query Available or Status.
	availabilityHandler func(bool)

	// registerMu serializes profile export/registration so an owner-return
	// retry cannot race a manual Register or create a second registration.
	registerMu sync.Mutex

	mu           sync.Mutex
	links        map[string]*Link
	pending      map[string]chan *Link
	abandoned    map[string]chan *Link
	connectLocks map[string]*connectLockEntry
	closed       bool
	// available reports whether the profile object is registered. A platform
	// service restart calls Release and leaves the manager alive but unusable,
	// so reconnect must fall back to LAN until it is registered.
	available bool
	// ownerPresent tracks the current platform service owner. ownerGen
	// invalidates an in-flight Register that completes after a loss/return.
	ownerPresent bool
	ownerGen     uint64
	// lastDialError is the class label (status.go dialErrorClass) of the most
	// recent failed Connect dial; empty after a successful dial. Guarded by mu.
	lastDialError string
	watchStarted  bool
	watchCancel   func()
	reregistering bool

	lifecycleCtx      context.Context
	lifecycleCancel   context.CancelFunc
	retryBase         time.Duration
	unregisterTimeout time.Duration
	closeSettle       time.Duration

	done chan struct{}
}

// NewManager opens the platform backend. Register must be called before use.
func NewManager(adapter string, settle, payloadIdle time.Duration, logger log.Logger) (*Manager, error) {
	if settle <= 0 {
		settle = 500 * time.Millisecond
	}
	lifecycleCtx, lifecycleCancel := context.WithCancel(context.Background())
	m := &Manager{
		logger:            logger,
		settle:            settle,
		payloadIdle:       payloadIdle,
		links:             make(map[string]*Link),
		pending:           make(map[string]chan *Link),
		abandoned:         make(map[string]chan *Link),
		connectLocks:      make(map[string]*connectLockEntry),
		done:              make(chan struct{}),
		ownerPresent:      true,
		lifecycleCtx:      lifecycleCtx,
		lifecycleCancel:   lifecycleCancel,
		retryBase:         200 * time.Millisecond,
		unregisterTimeout: 2 * time.Second,
		closeSettle:       defaultLinkCloseSettle,
	}
	backend, err := newPlatform(adapter, logger, m.deliverConn)
	if err != nil {
		lifecycleCancel()
		return nil, err
	}
	m.platform = backend
	return m, nil
}

// SetHandler installs the callback for inbound links.
func (m *Manager) SetHandler(handler func(*Link)) {
	m.mu.Lock()
	m.handler = handler
	m.mu.Unlock()
}

// SetAvailabilityHandler installs a callback for registered/unregistered
// transitions. It replaces any previous handler and is never called after
// Close. The callback runs without the manager lock, so it may call Available.
func (m *Manager) SetAvailabilityHandler(handler func(bool)) {
	m.mu.Lock()
	m.availabilityHandler = handler
	m.mu.Unlock()
}

// registerProfileTimeout bounds one startup registration attempt when the
// caller ctx has no deadline: a wedged bluetoothd must not block daemon
// startup (and with it LAN) forever.
const registerProfileTimeout = 10 * time.Second

// Register exports the profile object and registers it with the platform
// service. Omitting Role lets BlueZ use the same profile for incoming and
// outgoing RFCOMM.
func (m *Manager) Register(ctx context.Context) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, registerProfileTimeout)
		defer cancel()
	}
	regCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Close cancels lifecycleCtx; make an in-flight startup registration
	// abandon its platform call instead of completing after shutdown.
	if m.lifecycleCtx != nil {
		stop := context.AfterFunc(m.lifecycleCtx, cancel)
		defer stop()
	}
	err := m.registerProfile(regCtx)
	// Watch even when the first registration fails: the platform service may
	// start later, and the watcher can re-register without a daemon restart.
	m.startOwnerWatch()
	return err
}

// Available reports whether the profile is currently registered.
func (m *Manager) Available() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.closed && m.available
}

// defaultLinkCloseSettle bounds how long Close holds links open at shutdown.
// Android parses our identity on its server thread after sending its own;
// closing the link before that parse finishes aborts the handshake and
// wedges its accept loop for ~30 s, which then masquerades as a failed
// restart. Matches the settle the hardware tests use before closing.
const defaultLinkCloseSettle = 3 * time.Second

// Close unregisters the profile and closes all links.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.available = false
	m.availabilityHandler = nil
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
	watchCancel := m.watchCancel
	m.watchCancel = nil
	close(m.done)
	m.mu.Unlock()

	if m.lifecycleCancel != nil {
		m.lifecycleCancel()
	}
	if watchCancel != nil {
		watchCancel()
	}
	for _, wait := range pending {
		select {
		case wait <- nil:
		default:
		}
	}
	if len(links) > 0 {
		settle := m.closeSettle
		if settle <= 0 {
			settle = defaultLinkCloseSettle
		}
		time.Sleep(settle)
	}
	for _, link := range links {
		_ = link.Close()
	}
	// Serialize with an in-flight export/register so an owner-return retry
	// cannot re-export the profile after this teardown. lifecycleCancel makes
	// the platform call return; the waiter then sees closed and exits.
	m.registerMu.Lock()
	defer m.registerMu.Unlock()
	if m.platform != nil {
		budget := m.unregisterTimeout
		if budget <= 0 {
			budget = 2 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		if err := m.platform.Unregister(ctx); err != nil {
			m.logger.Warn("bluetooth: unregister profile", log.Error(err))
		}
		cancel()
		if err := m.platform.Unexport(); err != nil {
			m.logger.Warn("bluetooth: unexport profile", log.Error(err))
		}
		if err := m.platform.Close(); err != nil {
			m.logger.Warn("bluetooth: close platform", log.Error(err))
		}
	}
	return nil
}

// Connect opens a profile connection to a known platform device and waits for
// the RFCOMM stream. The phone must already be paired and visible to the OS.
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

	if err := m.platform.Dial(ctx, address); err != nil {
		m.recordDialError(err)
		m.removePending(address)
		return nil, err
	}

	select {
	case link := <-wait:
		if link == nil {
			m.recordDialErrorClass("closed")
			return nil, fmt.Errorf("bluetooth: connection to %s closed", address)
		}
		m.recordDialErrorClass("")
		return link, nil
	case <-ctx.Done():
		m.recordDialError(ctx.Err())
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

// deliverConn wraps a raw platform stream and either satisfies a pending
// Connect or hands an inbound link to the daemon.
func (m *Manager) deliverConn(address string, raw net.Conn, incoming bool) {
	if raw == nil {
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
		_ = raw.Close()
		return
	}
	// BlueZ reports both directions through the same callback, so a stream is
	// only inbound when no dial attempt owns its address.
	if pending != nil || abandoned != nil {
		incoming = false
	}

	if m.settle > 0 {
		timer := time.NewTimer(m.settle)
		select {
		case <-timer.C:
		case <-m.done:
			timer.Stop()
			_ = raw.Close()
			return
		}
	}

	link, err := m.newLink(address, raw, incoming)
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

func (m *Manager) registerProfile(ctx context.Context) error {
	m.registerMu.Lock()
	defer m.registerMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return fmt.Errorf("bluetooth: manager closed")
	}
	prof := m.profile
	if prof == nil {
		prof = &profile{manager: m}
		m.profile = prof
	}
	gen := m.ownerGen
	ownerPresent := m.ownerPresent
	m.mu.Unlock()

	if err := m.platform.Export(prof); err != nil {
		return fmt.Errorf("bluetooth: export profile: %w", err)
	}
	if err := m.platform.Register(ctx); err != nil {
		return fmt.Errorf("bluetooth: register profile: %w", err)
	}

	m.mu.Lock()
	// A loss or another owner change while Register was in flight invalidates
	// this result; do not advertise an unavailable transport.
	registered := !m.closed && m.ownerPresent && m.ownerGen == gen && ownerPresent
	notify := false
	var notifyHandler func(bool)
	if registered {
		notify = !m.available
		m.available = true
		notifyHandler = m.availabilityHandler
	}
	m.mu.Unlock()
	if registered {
		m.logger.Info("bluetooth: profile registered", log.String("service_uuid", ServiceUUID))
	} else {
		m.logger.Debug("bluetooth: profile registration superseded by owner change")
	}
	if notify && notifyHandler != nil {
		notifyHandler(true)
	}
	return nil
}

func (m *Manager) startOwnerWatch() {
	m.mu.Lock()
	if m.closed || m.watchStarted {
		m.mu.Unlock()
		return
	}
	m.watchStarted = true
	ctx := m.lifecycleCtx
	m.mu.Unlock()

	changes, cancel, err := m.platform.WatchOwner(ctx)
	if err != nil {
		m.mu.Lock()
		m.watchStarted = false
		m.mu.Unlock()
		m.logger.Warn("bluetooth: watch platform owner", log.Error(err))
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return
	}
	m.watchCancel = cancel
	m.mu.Unlock()
	go m.watchOwner(ctx, changes)
}

func (m *Manager) watchOwner(ctx context.Context, changes <-chan bool) {
	for {
		select {
		case <-ctx.Done():
			return
		case present, ok := <-changes:
			if !ok {
				return
			}
			if present {
				m.mu.Lock()
				if m.closed {
					m.mu.Unlock()
					return
				}
				m.ownerPresent = true
				m.ownerGen++
				m.mu.Unlock()
				m.scheduleReregister()
				continue
			}
			m.handleOwnerLoss()
		}
	}
}

// handleOwnerLoss drops links and pending dials when the platform service
// disappears. It is also called by Profile1.Release, which BlueZ invokes before
// removing the profile. It never unregisters the profile: BlueZ is already
// tearing it down.
func (m *Manager) handleOwnerLoss() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.ownerPresent = false
	m.ownerGen++
	wasAvailable := m.available
	m.available = false
	notifyHandler := m.availabilityHandler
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
	if wasAvailable && notifyHandler != nil {
		notifyHandler(false)
	}
}

func (m *Manager) scheduleReregister() {
	m.mu.Lock()
	if m.closed || m.available || m.reregistering || m.lifecycleCtx == nil {
		m.mu.Unlock()
		return
	}
	m.reregistering = true
	ctx := m.lifecycleCtx
	base := m.retryBase
	m.mu.Unlock()

	if base <= 0 {
		base = 200 * time.Millisecond
	}
	go func() {
		defer func() {
			m.mu.Lock()
			m.reregistering = false
			m.mu.Unlock()
		}()
		backoff := base
		// Unbounded, like the pre-split BlueZ reregister loop it replaces:
		// a bluetoothd that stays down longer than a few attempts must
		// still recover when it returns, not strand Bluetooth until the
		// daemon restarts. The owner watcher re-triggers on flap, but a
		// wedged register while the owner is present has no other retry.
		for attempt := 1; ; attempt++ {
			regCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := m.registerProfile(regCtx)
			cancel()
			if err == nil && m.Available() {
				return
			}
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				// Superseded by an owner change mid-registration: the
				// platform call succeeded but nothing is registered.
				m.logger.Debug("bluetooth: profile registration superseded, retrying")
			} else if attempt <= 3 {
				m.logger.Warn("bluetooth: profile re-register failed",
					log.Int("attempt", attempt), log.Error(err))
			} else {
				m.logger.Debug("bluetooth: profile re-register failed, retrying",
					log.Int("attempt", attempt), log.Error(err))
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if backoff < 5*time.Second {
				backoff *= 2
			}
		}
	}()
}
