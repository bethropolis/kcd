package daemon

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// bluetoothAvailable reports whether the platform Bluetooth profile is
// registered. A service restart calls Release; the manager stays non-nil but
// cannot dial, so callers must not let it suppress LAN fallback.
func (env *transportEnv) bluetoothAvailable() bool {
	if env.bluetoothReady != nil {
		return env.bluetoothReady()
	}
	return env.bluetooth != nil && env.bluetooth.Available()
}

// bluetoothLANProbeDelay lets the peer's LAN listener come up after a
// Bluetooth handshake. Android broadcasts on a network change, but a daemon or
// Bluetooth reconnect can happen after that broadcast was already sent; one
// probe gives LAN its preference without a periodic timer.
const bluetoothLANProbeDelay = 5 * time.Second

// probeLANAfterBluetooth makes one LAN attempt after a Bluetooth session is
// established. A successful dial replaces the Bluetooth session; a failed one
// leaves it in place.
func (env *transportEnv) probeLANAfterBluetooth(ctx context.Context, dev *device.Device) {
	timer := time.NewTimer(bluetoothLANProbeDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	if env.cfg.Bluetooth.Prefer != "lan" || !dev.UsesBluetooth() || dev.State() != device.StatePaired {
		return
	}
	ip := dev.LastIP()
	if ip == nil {
		return
	}
	env.logger.Debug("bluetooth: probing LAN before settling on Bluetooth",
		log.String("device_id", dev.ID()),
		log.String("ip", ip.String()))
	env.Dial(ctx, ip, reconnectPort(dev, env.cfg.TCPPort), dev.ID(), protocol.ProtocolVersion, false)
}

// bluetoothReconnectCap is the maximum wait between Bluetooth dials. A
// sighting-driven loop parks until fallback_max, matching the LAN loop, so an
// absent phone does not page the radio every max_backoff interval.
func bluetoothReconnectCap(cfg *config.Config) time.Duration {
	if cfg.Reconnect.SightingDriven {
		return config.Duration(cfg.Reconnect.FallbackMax)
	}
	return config.Duration(cfg.Reconnect.MaxBackoff)
}

// buildBluetoothIdentity includes the local certificate because Bluetooth has
// no TLS handshake to carry it.
func buildBluetoothIdentity(cfg *config.Config, incoming, outgoing []string, certificate string) (*protocol.Packet, error) {
	return protocol.NewIdentityPacketWithCertificate(
		cfg.DeviceID, cfg.DeviceName, cfg.DeviceType, 0,
		incoming, outgoing, certificate,
	)
}

func certificatePEM(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// bluetoothManager is the daemon-facing subset of bluetooth.Manager. The
// interface keeps startup retention and availability wiring testable without a
// live platform backend.
type bluetoothManager interface {
	SetHandler(func(*bluetooth.Link))
	SetAvailabilityHandler(func(bool))
	Register(context.Context) error
	Available() bool
	Connect(context.Context, string) (*bluetooth.Link, error)
	Status(context.Context) (bluetooth.Status, error)
	Close() error
}

// newBluetoothManager is a seam for tests; production always constructs the
// platform-backed manager.
var newBluetoothManager = func(adapter string, settle, payloadIdle time.Duration, logger log.Logger, publishIncoming bool) (bluetoothManager, error) {
	return bluetooth.NewManager(adapter, settle, payloadIdle, logger, publishIncoming)
}

// classifyBluetoothDialError is a seam so reconnect-policy tests can drive
// typed dial classes without importing platform error packages.
var classifyBluetoothDialError = bluetooth.ClassifyDialError

// startBluetooth registers the platform Bluetooth profile. A missing adapter,
// missing BlueZ, or an unsupported platform must not prevent the LAN transport
// from starting, so callers log and continue.
func startBluetooth(ctx context.Context, env *transportEnv, certificate string) error {
	if !env.cfg.Bluetooth.Enabled {
		return nil
	}
	mgr, err := newBluetoothManager(
		env.cfg.Bluetooth.Adapter,
		config.Duration(env.cfg.Bluetooth.SettleDelay),
		config.Duration(env.cfg.Network.TransferIdleTimeout),
		env.logger,
		env.cfg.Bluetooth.PublishIncoming,
	)
	if err != nil {
		// An unsupported platform is expected, not a startup failure. Report
		// it once at info level and leave LAN untouched.
		if errors.Is(err, bluetooth.ErrUnsupported) {
			if env.cfg.Bluetooth.Adapter != "" {
				env.logger.Warn("bluetooth: transport unsupported; configured adapter is ignored", log.Error(err))
			} else {
				env.logger.Info("bluetooth: transport unsupported on this platform", log.Error(err))
			}
			return nil
		}
		return err
	}
	incoming, outgoing := env.plugins.Capabilities()
	identity, err := buildBluetoothIdentity(env.cfg, incoming, outgoing, certificate)
	if err != nil {
		_ = mgr.Close()
		return err
	}
	env.bluetooth = mgr
	env.bluetoothIdentity = identity
	mgr.SetHandler(func(link *bluetooth.Link) {
		env.handleBluetoothLink(ctx, link)
	})
	mgr.SetAvailabilityHandler(func(available bool) {
		if !available {
			env.logger.Debug("bluetooth: transport unavailable; LAN remains active")
			return
		}
		env.logger.Info("bluetooth: transport available; resuming paired reconnects")
		env.StartBluetoothReconnects(ctx)
	})
	if err := mgr.Register(ctx); err != nil {
		// Keep the manager and its owner watcher alive. A later platform
		// service return can register the profile and fire the availability
		// callback without restarting the daemon.
		return err
	}
	return nil
}

func (env *transportEnv) handleBluetoothLink(ctx context.Context, link *bluetooth.Link) {
	conn := transport.NewBluetoothConn(link.Conn, link.Address, nil)
	conn.SetPayloadLink(link.Payload)
	if err := env.HandleBluetoothConnection(ctx, conn, "", false); err != nil {
		env.logger.Warn("bluetooth: connection rejected",
			log.String("address", link.Address),
			log.Error(err))
		_ = conn.Close()
	}
}

// DialBluetooth connects to a known platform Bluetooth device and performs the
// identity exchange. The caller owns the resulting device connection through
// the registry.
func (env *transportEnv) DialBluetooth(ctx context.Context, address, expectedPeerID string, manual bool) error {
	if env.bluetooth == nil {
		return fmt.Errorf("bluetooth transport is not enabled")
	}
	if !env.bluetooth.Available() {
		return fmt.Errorf("bluetooth profile is not registered")
	}
	normalized, err := bluetooth.NormalizeAddress(address)
	if err != nil {
		return err
	}
	timeout := config.Duration(env.cfg.Bluetooth.ConnectTimeout)
	connectCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		connectCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	link, err := env.bluetooth.Connect(connectCtx, normalized)
	if err != nil {
		return err
	}
	conn := transport.NewBluetoothConn(link.Conn, link.Address, nil)
	conn.SetPayloadLink(link.Payload)
	// Use the caller's lifetime for the session; the connect timeout only
	// bounds BlueZ service discovery, not the device read/write loops.
	if err := env.HandleBluetoothConnection(ctx, conn, expectedPeerID, manual); err != nil {
		_ = conn.Close()
		return err
	}
	return nil
}

// bluetoothReconnectTargets returns paired Bluetooth devices that are offline
// and therefore need a startup dial.
func bluetoothReconnectTargets(devs []*device.Device) []*device.Device {
	var out []*device.Device
	for _, dev := range devs {
		if dev.State() != device.StatePaired || dev.IsConnected() || !dev.UsesBluetooth() {
			continue
		}
		out = append(out, dev)
	}
	return out
}

// StartBluetoothReconnects redials paired Bluetooth devices left offline by a
// daemon restart. Session drops already start the loop; without this, a restart
// waits for the phone to dial in instead of reconnecting immediately.
func (env *transportEnv) StartBluetoothReconnects(ctx context.Context) {
	if !env.bluetoothAvailable() {
		return
	}
	for _, dev := range bluetoothReconnectTargets(env.devices.List()) {
		if !dev.TryReconnect() {
			continue
		}
		go env.ReconnectBluetoothWithBackoff(ctx, dev)
	}
}

// reconnectWarnInterval rate-limits cause-change warnings so an alternating
// error cannot turn a long outage into a log flood.
const reconnectWarnInterval = time.Minute

// ReconnectBluetoothWithBackoff redials a paired Bluetooth device until it
// reconnects, is unpaired, the context ends, or stale_after passes.
func (env *transportEnv) ReconnectBluetoothWithBackoff(ctx context.Context, dev *device.Device) {
	address := dev.BluetoothAddress()
	if address == "" || !env.bluetoothAvailable() {
		dev.ReconnectDone()
		return
	}
	defer dev.ReconnectDone()

	opts := env.cfg
	logger := env.logger
	waitCap := bluetoothReconnectCap(opts)
	staleAfter := time.Duration(0)
	if opts.Reconnect.SightingDriven {
		staleAfter = config.Duration(opts.Reconnect.StaleAfter)
	}
	attempt := dev.ReconnectAttempt()
	firstAttempt := true
	started := time.Now()
	warned := false
	lastWarn := time.Time{}
	lastCause := ""
	lastAmbiguousCause := ""

	logger.Info("bluetooth: starting auto-reconnect",
		log.String("device_id", dev.ID()),
		log.String("address", address),
	)

	for {
		if ctx.Err() != nil || dev.State() != device.StatePaired || dev.IsConnected() {
			return
		}
		lastSeen := dev.LastSeen()
		// The first attempt is unconditional: startup must try even when the
		// persisted last_seen is older than the sighting-driven horizon.
		if !firstAttempt && staleAfter > 0 && !lastSeen.IsZero() && time.Since(lastSeen) > staleAfter {
			logger.Info("bluetooth: device stale, giving up",
				log.String("device_id", dev.ID()),
				log.Duration("stale_after", staleAfter))
			return
		}

		if !firstAttempt {
			backoff := device.ReconnectBackoff(attempt, waitCap, config.Duration(opts.Reconnect.InitialBackoff))
			logger.Debug("bluetooth: waiting before next attempt",
				log.String("device_id", dev.ID()),
				log.Int("attempt", attempt+1),
				log.Duration("backoff", backoff))

			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-dev.ReconnectWake():
				timer.Stop()
			case <-timer.C:
			}
			if dev.IsConnected() || dev.State() != device.StatePaired {
				return
			}
		}
		firstAttempt = false

		logger.Info("bluetooth: dialling",
			log.String("device_id", dev.ID()),
			log.String("address", address),
			log.Int("attempt", attempt+1))
		if err := env.DialBluetooth(ctx, address, dev.ID(), false); err != nil {
			cause := err.Error()
			switch classifyBluetoothDialError(err) {
			case bluetooth.DialActionWaitAvailable:
				// No dial can fix an unpaired device or a powered-off
				// controller. Exit without consuming backoff: the
				// deferred ReconnectDone frees the device and the
				// availability handler (startBluetooth) restarts this
				// loop when the transport returns.
				logger.Warn("bluetooth: reconnect paused until Bluetooth is available",
					log.String("device_id", dev.ID()),
					log.String("address", address),
					log.Int("attempt", attempt+1),
					log.Duration("elapsed", time.Since(started)),
					log.Error(err))
				return
			case bluetooth.DialActionRetryLinkRefresh:
				// The next dial refreshes the inherited link again, so
				// this is an expected first-dial outcome, not an outage:
				// keep it at debug instead of warning on every attempt.
				logger.Debug("bluetooth: reconnect attempt failed",
					log.String("device_id", dev.ID()),
					log.Int("attempt", attempt+1),
					log.Error(err))
			case bluetooth.DialActionRetryAmbiguousService:
				// The error text names both channels; warn once per
				// distinct pair so the ambiguity is visible without a
				// warning per attempt.
				if cause != lastAmbiguousCause {
					logger.Warn("bluetooth: reconnect attempt failed",
						log.String("device_id", dev.ID()),
						log.String("address", address),
						log.Int("attempt", attempt+1),
						log.Duration("elapsed", time.Since(started)),
						log.Error(err))
					lastAmbiguousCause = cause
				} else {
					logger.Debug("bluetooth: reconnect attempt failed",
						log.String("device_id", dev.ID()),
						log.Int("attempt", attempt+1),
						log.Error(err))
				}
			default:
				// Surface the first failure and any new cause at warn: a
				// 65-minute outage must not need debug logging to
				// explain itself.
				if !warned || (cause != lastCause && time.Since(lastWarn) >= reconnectWarnInterval) {
					logger.Warn("bluetooth: reconnect attempt failed",
						log.String("device_id", dev.ID()),
						log.String("address", address),
						log.Int("attempt", attempt+1),
						log.Duration("elapsed", time.Since(started)),
						log.Error(err))
					warned = true
					lastWarn = time.Now()
				} else {
					logger.Debug("bluetooth: reconnect attempt failed",
						log.String("device_id", dev.ID()),
						log.Int("attempt", attempt+1),
						log.Error(err))
				}
				lastCause = cause
			}
			attempt++
			continue
		}
		logger.Info("bluetooth: auto-reconnect succeeded",
			log.String("device_id", dev.ID()),
			log.Int("attempts", attempt+1))
		dev.SetReconnectAttempt(attempt + 1)
		return
	}
}
