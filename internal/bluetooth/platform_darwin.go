//go:build darwin

package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"

	"github.com/bethropolis/kcd/internal/bluetooth/macbridge"
	"github.com/bethropolis/kcd/internal/log"
)

// Backend returns the Bluetooth backend name for this platform.
func Backend() string { return "IOBluetooth" }

// Probe checks that the IOBluetooth frameworks load and that the controller is
// powered. It does not list paired devices, so it does not trigger the TCC
// permission prompt.
func Probe(ctx context.Context, adapter string) error {
	err := macbridge.Probe(ctx)
	if err == nil {
		return nil
	}
	if errors.Is(err, macbridge.ErrFrameworkUnavailable) {
		return fmt.Errorf("%w: IOBluetooth: %w", ErrUnsupported, err)
	}
	if strings.TrimSpace(adapter) != "" {
		return fmt.Errorf("bluetooth: IOBluetooth %q adapter is ignored on macOS: %w", strings.TrimSpace(adapter), err)
	}
	return fmt.Errorf("bluetooth: IOBluetooth: %w", err)
}

type macBridge interface {
	PowerState(context.Context) (bool, error)
	PairedDevices(context.Context) ([]macbridge.PairedDevice, error)
	Dial(context.Context, string) (net.Conn, error)
	EnableIncoming(context.Context) error
	DisableIncoming(context.Context) error
	WatchPower(context.Context) (<-chan macbridge.PowerEvent, func(), error)
	LinkOwned(string) bool
	Done() <-chan struct{}
	Close() error
}

// openMacBridge is a seam so the platform classification is testable without
// loading IOBluetooth.
var openMacBridge = macbridge.Open

type darwinPlatform struct {
	bridge          macBridge
	deliver         func(address string, raw net.Conn, incoming bool)
	logger          log.Logger
	publishIncoming bool

	mu      sync.Mutex
	profile *profile
	state   macbridge.Registration
}

func newPlatform(adapter string, logger log.Logger, deliver func(address string, raw net.Conn, incoming bool), publishIncoming ...bool) (platform, error) {
	bridge, err := openMacBridge(logger, deliver)
	if err != nil {
		// Only a missing framework means the platform has no usable backend.
		// Delegate, run-loop, and already-open failures are real errors that
		// doctor and the daemon must not hide as an expected unsupported state.
		if errors.Is(err, macbridge.ErrFrameworkUnavailable) {
			return nil, fmt.Errorf("%w: IOBluetooth: %w", ErrUnsupported, err)
		}
		return nil, fmt.Errorf("bluetooth: open IOBluetooth bridge: %w", err)
	}
	adapter = strings.TrimSpace(adapter)
	if adapter != "" {
		logger.Warn("bluetooth: adapter is ignored on macOS; the single controller is used",
			log.String("adapter", adapter))
	}
	publish := len(publishIncoming) > 0 && publishIncoming[0]
	return &darwinPlatform{
		bridge:          bridge,
		deliver:         deliver,
		logger:          logger,
		publishIncoming: publish,
	}, nil
}

func (p *darwinPlatform) Export(prof *profile) error {
	p.mu.Lock()
	p.profile = prof
	p.mu.Unlock()
	return nil
}

// Register makes the outgoing transport available. Incoming SDP publication
// stays off until native evidence proves the bond check precedes the first data
// callback and the service dictionary shape is known.
func (p *darwinPlatform) Register(ctx context.Context) error {
	if p.bridge == nil {
		return fmt.Errorf("bluetooth: IOBluetooth bridge is not open")
	}
	if p.state.Registered() {
		return nil
	}
	powered, err := p.bridge.PowerState(ctx)
	if err != nil {
		return fmt.Errorf("bluetooth: read controller state: %w", err)
	}
	if !powered {
		return fmt.Errorf("bluetooth: register: %w", macbridge.ErrNotPowerOn)
	}
	incoming := false
	if p.publishIncoming && macbridge.IncomingSupportVerified {
		if err := p.bridge.EnableIncoming(ctx); err != nil {
			return fmt.Errorf("bluetooth: register incoming service: %w", err)
		}
		incoming = true
	} else if p.publishIncoming {
		p.logger.Debug("bluetooth: macOS incoming RFCOMM is disabled pending native bond-order evidence")
	} else {
		p.logger.Debug("bluetooth: incoming SDP publication disabled by bluetooth.publish_incoming")
	}
	if err := p.state.Register(incoming); err != nil {
		return fmt.Errorf("bluetooth: register: %w", err)
	}
	return nil
}

func (p *darwinPlatform) Unregister(ctx context.Context) error {
	p.state.Unregister()
	if p.bridge == nil {
		return nil
	}
	if err := p.bridge.DisableIncoming(ctx); err != nil {
		if errors.Is(err, macbridge.ErrBridgeClosed) || errors.Is(err, macbridge.ErrIncomingUnverified) {
			return nil
		}
		return fmt.Errorf("bluetooth: unregister incoming service: %w", err)
	}
	return nil
}

func (p *darwinPlatform) Unexport() error {
	p.mu.Lock()
	p.profile = nil
	p.mu.Unlock()
	return nil
}

// WatchOwner emits the measured controller state first, then every verified
// controller power transition: powered-off maps to false (owner loss, so the
// manager drops links and stops reconnecting) and powered-on maps to true
// (the manager re-registers and the availability handler fires). Bridge loss
// also maps to false. No polling is involved; see macbridge.WatchPower for
// the notification source and its hardware evidence.
func (p *darwinPlatform) WatchOwner(ctx context.Context) (<-chan bool, func(), error) {
	if p.bridge == nil {
		return nil, nil, fmt.Errorf("bluetooth: IOBluetooth bridge is not open")
	}
	events, stopEvents, err := p.bridge.WatchPower(ctx)
	if err != nil {
		return nil, nil, err
	}
	changes := make(chan bool, 2)
	done := make(chan struct{})
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			close(done)
			stopEvents()
		})
	}
	go func() {
		defer close(changes)
		defer stopEvents()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				powered := event.Kind != macbridge.PowerDown
				select {
				case changes <- powered:
				case <-ctx.Done():
					return
				case <-done:
					return
				}
			}
		}
	}()
	return changes, cancel, nil
}

// Status reads the controller power and OS-bonded devices from the bridge. It
// does not probe solely to fill optional fields and never reports config as
// observed state.
func (p *darwinPlatform) Status(ctx context.Context) (Status, error) {
	if p.bridge == nil {
		return Status{}, fmt.Errorf("bluetooth: IOBluetooth bridge is not open")
	}
	powered, err := p.bridge.PowerState(ctx)
	if err != nil {
		return Status{}, err
	}
	bonded, err := p.bridge.PairedDevices(ctx)
	if err != nil {
		return Status{PowerOn: powered}, err
	}
	devices := make([]PairedDevice, 0, len(bonded))
	for _, device := range bonded {
		address, err := NormalizeAddress(device.Address)
		if err != nil {
			// A malformed address cannot be dialled; skip it instead of
			// reporting a device that does not exist in canonical form.
			continue
		}
		devices = append(devices, PairedDevice{
			Address:   address,
			Name:      device.Name,
			Paired:    device.Paired,
			Connected: device.Connected,
			LinkOwned: p.bridge.LinkOwned(address),
		})
	}
	return Status{PowerOn: powered, Devices: devices}, nil
}

// Dial opens the KDE Connect RFCOMM service and delivers the raw stream to the
// shared manager. Delivery is skipped if the caller's context ended first.
func (p *darwinPlatform) Dial(ctx context.Context, address string) error {
	if p.bridge == nil {
		return fmt.Errorf("bluetooth: IOBluetooth bridge is not open")
	}
	if !p.state.Registered() {
		return fmt.Errorf("bluetooth: backend is not registered")
	}
	conn, err := p.bridge.Dial(ctx, address)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return fmt.Errorf("bluetooth: dial %s: %w", address, err)
	}
	p.deliver(address, conn, false)
	return nil
}

func (p *darwinPlatform) Close() error {
	p.state.Close()
	if p.bridge == nil {
		return nil
	}
	return p.bridge.Close()
}
