package bluetooth

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/bethropolis/kcd/internal/log"
)

// profileRegistrar owns the BlueZ Profile1 object and its registration. It is
// an interface so owner loss/return and registration retry can be tested
// without a live system bus.
type profileRegistrar interface {
	Export(*profile) error
	Register(context.Context) error
	Unregister(context.Context) error
	Unexport() error
	// WatchOwner reports true when org.bluez has an owner and false when it
	// disappears. The cancel function must be idempotent.
	WatchOwner(context.Context) (<-chan bool, func(), error)
}

// dbusRegistrar is the real system-bus implementation.
type dbusRegistrar struct {
	bus  *dbus.Conn
	path dbus.ObjectPath

	mu       sync.Mutex
	exported bool
}

func (r *dbusRegistrar) Export(p *profile) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exported {
		return nil
	}
	if err := r.bus.Export(p, r.path, profileInterface); err != nil {
		return err
	}
	r.exported = true
	return nil
}

func (r *dbusRegistrar) Register(ctx context.Context) error {
	opts := map[string]dbus.Variant{
		"Name":                  dbus.MakeVariant("kcd"),
		"RequireAuthentication": dbus.MakeVariant(true),
		"AutoConnect":           dbus.MakeVariant(false),
	}
	obj := r.bus.Object(bluezService, dbus.ObjectPath("/org/bluez"))
	return obj.CallWithContext(ctx, profileManager+".RegisterProfile", 0, r.path, ServiceUUID, opts).Err
}

func (r *dbusRegistrar) Unregister(ctx context.Context) error {
	obj := r.bus.Object(bluezService, dbus.ObjectPath("/org/bluez"))
	return obj.CallWithContext(ctx, profileManager+".UnregisterProfile", 0, r.path).Err
}

func (r *dbusRegistrar) Unexport() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.exported {
		return nil
	}
	r.exported = false
	return r.bus.Export(nil, r.path, profileInterface)
}

func (r *dbusRegistrar) WatchOwner(ctx context.Context) (<-chan bool, func(), error) {
	opts := []dbus.MatchOption{
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchObjectPath(dbus.ObjectPath("/org/freedesktop/DBus")),
		dbus.WithMatchArg(0, bluezService),
	}
	if err := r.bus.AddMatchSignal(opts...); err != nil {
		return nil, nil, err
	}
	signals := make(chan *dbus.Signal, 16)
	r.bus.Signal(signals)
	out := make(chan bool, 4)
	done := make(chan struct{})
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			close(done)
			r.bus.RemoveSignal(signals)
			// A wedged system bus must not hold up daemon shutdown; the
			// match rule is harmless if this best-effort removal is lost.
			go func() { _ = r.bus.RemoveMatchSignal(opts...) }()
		})
	}
	go func() {
		defer close(out)
		// Report the current owner so a registration failure at startup can
		// recover even if BlueZ does not change owner again.
		var hasOwner bool
		busObj := r.bus.Object("org.freedesktop.DBus", dbus.ObjectPath("/org/freedesktop/DBus"))
		if call := busObj.CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, bluezService); call.Err == nil {
			_ = call.Store(&hasOwner)
		}
		select {
		case out <- hasOwner:
		case <-done:
			return
		case <-ctx.Done():
			return
		}
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case sig, ok := <-signals:
				if !ok {
					return
				}
				if sig == nil || sig.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(sig.Body) < 3 {
					continue
				}
				name, _ := sig.Body[0].(string)
				if name != bluezService {
					continue
				}
				newOwner, _ := sig.Body[2].(string)
				select {
				case out <- newOwner != "":
				case <-done:
					return
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, cancel, nil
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

	if err := m.registrar.Export(prof); err != nil {
		return fmt.Errorf("bluetooth: export profile: %w", err)
	}
	if err := m.registrar.Register(ctx); err != nil {
		return fmt.Errorf("bluetooth: register profile: %w", err)
	}

	m.mu.Lock()
	// A loss or another owner change while RegisterProfile was in flight
	// invalidates this result; do not advertise an unavailable transport.
	registered := !m.closed && m.ownerPresent && m.ownerGen == gen && ownerPresent
	if registered {
		m.available = true
	}
	m.mu.Unlock()
	if registered {
		m.logger.Info("bluetooth: profile registered", log.String("service_uuid", ServiceUUID))
	} else {
		m.logger.Debug("bluetooth: profile registration superseded by owner change")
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

	changes, cancel, err := m.registrar.WatchOwner(ctx)
	if err != nil {
		m.mu.Lock()
		m.watchStarted = false
		m.mu.Unlock()
		m.logger.Warn("bluetooth: watch BlueZ owner", log.Error(err))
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

// handleOwnerLoss drops links and pending dials when BlueZ disappears. It is
// also called by Profile1.Release, which BlueZ invokes before removing the
// profile. It never unregisters the profile: BlueZ is already tearing it down.
func (m *Manager) handleOwnerLoss() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.ownerPresent = false
	m.ownerGen++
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
}

func (m *Manager) scheduleReregister() {
	m.mu.Lock()
	if m.closed || m.available || m.reregistering {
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
		for attempt := 1; attempt <= 5; attempt++ {
			regCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := m.registerProfile(regCtx)
			cancel()
			if err == nil {
				return
			}
			if ctx.Err() != nil {
				return
			}
			m.logger.Warn("bluetooth: profile re-register failed",
				log.Int("attempt", attempt), log.Error(err))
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
