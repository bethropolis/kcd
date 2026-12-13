package daemon

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// Returning an error ensures the caller can close the connection if it fails mid-setup.
func handleNewConnection(ctx context.Context, conn *transport.Conn, identity *protocol.Packet, preTLS *protocol.IdentityBody, expectedPeerID string, devices *device.Registry, plugins *plugin.Registry, localDeviceID string, cfg *tls.Config, logger log.Logger, opts *config.Config) error {
	env := &transportEnv{
		tls:      cfg,
		identity: identity,
		devices:  devices,
		plugins:  plugins,
		localID:  localDeviceID,
		cfg:      opts,
		logger:   logger,
	}
	return env.HandleNewConnection(ctx, conn, preTLS, expectedPeerID)
}

func (env *transportEnv) HandleNewConnection(ctx context.Context, conn *transport.Conn, preTLS *protocol.IdentityBody, expectedPeerID string) error {
	deadline := time.Now().Add(config.Duration(env.cfg.Network.HandshakeTimeout))
	if err := conn.SetReadDeadline(deadline); err != nil {
		return fmt.Errorf("set handshake read deadline: %w", err)
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return fmt.Errorf("set handshake write deadline: %w", err)
	}
	defer conn.SetReadDeadline(time.Time{})
	defer conn.SetWriteDeadline(time.Time{})

	if err := conn.WritePacket(env.identity); err != nil {
		return fmt.Errorf("failed to send identity: %w", err)
	}
	peerBody, err := readPeerIdentity(conn)
	if err != nil {
		return err
	}
	if preTLS == nil {
		return fmt.Errorf("missing pre-TLS identity")
	}
	if !protocol.ValidDeviceID(peerBody.DeviceID) {
		return fmt.Errorf("invalid device ID %q", peerBody.DeviceID)
	}
	if (preTLS.DeviceID != "" && peerBody.DeviceID != preTLS.DeviceID) ||
		(preTLS.ProtocolVersion > 0 && peerBody.ProtocolVersion != preTLS.ProtocolVersion) {
		return fmt.Errorf("post-TLS identity differs from pre-TLS identity")
	}
	if expectedPeerID != "" && peerBody.DeviceID != expectedPeerID {
		return fmt.Errorf("post-TLS device ID %q does not match target %q", peerBody.DeviceID, expectedPeerID)
	}

	peerCert := conn.PeerCert()
	if peerCert == nil {
		return fmt.Errorf("no peer certificate presented")
	}
	if !cert.MatchesDeviceID(peerCert, peerBody.DeviceID) {
		return fmt.Errorf("certificate CN (%s) doesn't match device ID (%s)", peerCert.Subject.CommonName, peerBody.DeviceID)
	}
	return env.finishConnection(ctx, conn, *peerBody, peerCert, false)
}

// HandleBluetoothConnection runs the certificate-in-identity handshake used by
// the native Bluetooth transport. Both directions write their identity while
// reading the peer's: BlueZ's Profile1 callbacks do not say whether an RFCOMM
// link was inbound or outbound, so two sides that dialled at the same time
// would otherwise both wait to read and deadlock until the handshake timeout.
func (env *transportEnv) HandleBluetoothConnection(ctx context.Context, conn *transport.Conn, expectedPeerID string, manual bool) error {
	deadline := time.Now().Add(config.Duration(env.cfg.Network.HandshakeTimeout))
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return fmt.Errorf("set bluetooth handshake write deadline: %w", err)
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		return fmt.Errorf("set bluetooth handshake read deadline: %w", err)
	}
	defer conn.SetWriteDeadline(time.Time{})
	defer conn.SetReadDeadline(time.Time{})

	identity := env.bluetoothIdentity
	if identity == nil {
		identity = env.identity
	}

	// The identity carries only public metadata (device ID, name, capabilities,
	// certificate), and BlueZ RequireAuthentication already binds the RFCOMM
	// link to an OS-level bonded device. Sending it concurrently with the read
	// is what lets a simultaneous pair of dials complete.
	writeErr := make(chan error, 1)
	go func() { writeErr <- conn.WritePacket(identity) }()

	peerBody, err := readPeerIdentity(conn)
	if err != nil {
		// The writer may still be blocked on the mux credit window. Expire
		// its deadline and join it before the deferred deadline clear runs;
		// otherwise the goroutine outlives the connection setup.
		_ = conn.SetWriteDeadline(time.Now())
		// Only a completed write leaves a peer-side parse to protect; a
		// failed write means the phone never received our identity.
		if werr := <-writeErr; werr == nil {
			settleBluetoothHandshake(ctx)
		}
		return err
	}
	if err := <-writeErr; err != nil {
		return fmt.Errorf("failed to send bluetooth identity: %w", err)
	}
	// Shutdown cancelled ctx after the exchange but before establishment:
	// settle so the caller does not close the link before the peer finishes
	// parsing, instead of starting session loops on a dead context.
	if err := ctx.Err(); err != nil {
		settleBluetoothHandshake(ctx)
		return err
	}
	// Both identities are on the wire now. Android's Bluetooth server thread
	// parses our identity after sending its own; if the caller closes the
	// channel before that parse finishes, the read hits EOF and Android
	// abandons its accept loop until the app restarts. Hold the link briefly
	// on every post-exchange failure so the peer can finish first.
	peerCert, err := validateBluetoothPeerIdentity(env.localID, peerBody, expectedPeerID)
	if err != nil {
		settleBluetoothHandshake(ctx)
		return err
	}
	conn.SetPeerCert(peerCert)
	if err := env.finishConnection(ctx, conn, *peerBody, peerCert, manual); err != nil {
		settleBluetoothHandshake(ctx)
		return err
	}
	return nil
}

// bluetoothHandshakeFailureSettle is how long a failed Bluetooth handshake
// stays open after the identity exchange so the peer can finish parsing our
// identity before the caller closes the channel.
const bluetoothHandshakeFailureSettle = 3 * time.Second

// bluetoothHandshakeFailureSettleDuration is the settle actually waited;
// tests in this package shorten it, production keeps the const above.
var bluetoothHandshakeFailureSettleDuration = bluetoothHandshakeFailureSettle

// settleBluetoothHandshake holds the link for the failure settle.
// It must ignore ctx cancellation: shutdown cancels ctx, and honouring
// that here would close the link before the peer finishes parsing.
func settleBluetoothHandshake(ctx context.Context) {
	duration := bluetoothHandshakeFailureSettleDuration
	if duration <= 0 {
		return
	}
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), duration)
	defer cancel()
	<-settleCtx.Done()
}

// validateBluetoothPeerIdentity authenticates the peer's certificate from its
// identity packet before the link is handed to the connection lifecycle.
func validateBluetoothPeerIdentity(localID string, peerBody *protocol.IdentityBody, expectedPeerID string) (*x509.Certificate, error) {
	if !protocol.ValidDeviceID(peerBody.DeviceID) {
		return nil, fmt.Errorf("invalid bluetooth device ID %q", peerBody.DeviceID)
	}
	if peerBody.ProtocolVersion <= 0 {
		return nil, fmt.Errorf("bluetooth identity has invalid protocol version %d", peerBody.ProtocolVersion)
	}
	if peerBody.TargetDeviceID != "" && peerBody.TargetDeviceID != localID {
		return nil, fmt.Errorf("bluetooth identity is addressed to another device")
	}
	if expectedPeerID != "" && peerBody.DeviceID != expectedPeerID {
		return nil, fmt.Errorf("bluetooth device ID %q does not match target %q", peerBody.DeviceID, expectedPeerID)
	}
	if peerBody.Certificate == "" {
		return nil, fmt.Errorf("bluetooth identity has no certificate")
	}
	peerCert, err := cert.ParsePEMCertificate(peerBody.Certificate)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if now.Before(peerCert.NotBefore) {
		return nil, fmt.Errorf("bluetooth certificate not valid before %s", peerCert.NotBefore.Format(time.RFC3339))
	}
	if now.After(peerCert.NotAfter) {
		return nil, fmt.Errorf("bluetooth certificate expired at %s", peerCert.NotAfter.Format(time.RFC3339))
	}
	if !cert.MatchesDeviceID(peerCert, peerBody.DeviceID) {
		return nil, fmt.Errorf("bluetooth certificate CN (%s) doesn't match device ID (%s)", peerCert.Subject.CommonName, peerBody.DeviceID)
	}
	return peerCert, nil
}

func readPeerIdentity(conn *transport.Conn) (*protocol.IdentityBody, error) {
	peerPkt, err := conn.ReadPacketBounded(protocol.MaxIdentityPacketSize)
	if err != nil {
		return nil, fmt.Errorf("failed to read peer identity: %w", err)
	}
	defer protocol.ReleasePacket(peerPkt)
	if peerPkt.Type != protocol.TypeIdentity {
		return nil, fmt.Errorf("expected identity packet, got %s", peerPkt.Type)
	}
	var peerBody protocol.IdentityBody
	if err := json.Unmarshal(peerPkt.Body, &peerBody); err != nil {
		return nil, fmt.Errorf("failed to unmarshal peer identity: %w", err)
	}
	return &peerBody, nil
}

func (env *transportEnv) finishConnection(ctx context.Context, conn *transport.Conn, peerBody protocol.IdentityBody, peerCert *x509.Certificate, manualBluetooth bool) error {
	opts := env.cfg
	devices := env.devices
	plugins := env.plugins
	logger := env.logger

	dev, ok := devices.Get(peerBody.DeviceID)
	safeDeviceName := protocol.SanitizeDeviceName(peerBody.DeviceName)
	if safeDeviceName == "" {
		return fmt.Errorf("empty device name")
	}
	certFP := cert.Fingerprint(peerCert)

	// Authenticate the peer before mutating an existing device or adding a new
	// one. A rejected identity must leave the device's name, protocol version,
	// LastSeen, capabilities, dial target, and pinned certificate unchanged.
	state := device.StateUnpaired
	pinned := ""
	if ok {
		if currentCert := dev.PeerCert(); currentCert != nil && cert.Fingerprint(currentCert) != certFP {
			return fmt.Errorf("certificate fingerprint mismatch on live link (possible MITM)")
		}
		state = dev.State()
		pinned = dev.CertFingerprint()
	}
	switch state {
	case device.StatePaired:
		if pinned == "" || pinned != certFP {
			return fmt.Errorf("certificate fingerprint mismatch (possible MITM)")
		}
	case device.StatePairRequested, device.StatePairRequestedByPeer:
		if pinned != "" && pinned != certFP {
			return fmt.Errorf("certificate fingerprint mismatch during pairing")
		}
	}

	if !ok {
		dev = device.NewDevice(peerBody.DeviceID, safeDeviceName, peerBody.DeviceType, logger)
	} else {
		dev.SetName(safeDeviceName)
	}
	dev.SetPeerProtocolVersion(peerBody.ProtocolVersion)
	dev.SetLastSeen(time.Now())
	switch state {
	case device.StatePaired:
		// The pinned fingerprint was validated above and is unchanged.
	case device.StatePairRequested, device.StatePairRequestedByPeer:
		if pinned == "" {
			dev.SetCertFingerprint(certFP)
		}
	default:
		// Unpaired devices may carry a stale pin from an earlier pairing;
		// adopt the certificate presented by this authenticated handshake.
		dev.SetCertFingerprint(certFP)
	}
	if !ok {
		// Register only after the authenticated identity is fully populated so
		// the device-added snapshot cannot expose half-initialized state.
		// Atomic: two concurrent first handshakes for one ID must not both
		// register a device. The loser fails closed instead of replacing it.
		if _, created := devices.GetOrCreate(peerBody.DeviceID, func() *device.Device { return dev }); !created {
			return fmt.Errorf("device %s registered concurrently", peerBody.DeviceID)
		}
	}

	if conn.Kind() == transport.KindTCP && conn.Payload() == nil && env.tls != nil {
		var peerIP net.IP
		if tcpAddr, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
			peerIP = tcpAddr.IP
		}
		sidechannel := transport.SidechannelOptions{
			Timeout:        config.Duration(env.cfg.Network.SidechannelTimeout),
			IdleTimeout:    config.Duration(env.cfg.Network.TransferIdleTimeout),
			KeepAliveIdle:  config.Duration(env.cfg.Network.KeepAliveIdle),
			MaxPayloadSize: env.cfg.Share.MaxFileSize,
			PortMin:        env.cfg.Share.PortMin,
			PortMax:        env.cfg.Share.PortMax,
		}
		acceptTimeout := time.Duration(env.cfg.Share.AcceptTimeoutSecs) * time.Second
		conn.SetPayloadLink(transport.NewLANPayloadLink(
			peerBody.DeviceID, certFP, peerIP, env.tls, env.logger, sidechannel, acceptTimeout,
		))
	}

	// A Bluetooth identity's TCP port is not a reachable dial target. Only
	// remember the port from an authenticated LAN handshake.
	if conn.Kind() == transport.KindTCP && validDialPort(peerBody.TCPPort) {
		dev.SetLastPort(peerBody.TCPPort)
	}

	dev.SetCapabilities(peerBody.IncomingCapabilities, peerBody.OutgoingCapabilities)

	logger.Debug("device connected",
		log.String("device_id", peerBody.DeviceID),
		log.String("device_name", safeDeviceName),
		log.String("transport", string(conn.Kind())),
		log.Int("protocol_version", peerBody.ProtocolVersion))

	// Enqueue returns true only when the read loop still owns the packet;
	// queued packets are released by the plugin worker.
	dispatch := func(ctx context.Context, sender *device.Device, pkt *protocol.Packet) bool {
		return plugins.Enqueue(ctx, sender, pkt)
	}

	onConnect := func(sender *device.Device) {
		// Open the dispatch gate only after Connect has installed this
		// session, and tie it to that session's generation. Opening it
		// earlier leaves a window where the old session's asynchronous
		// OnDisconnect closes the gate again, dropping every packet for the
		// new session.
		plugins.OpenDevice(sender.ID(), sender.SessionGeneration())
		notifyPluginsConnected(plugins, sender)
	}

	onDisconnect := func(sender *device.Device, generation uint64) {
		// OnDisconnect runs asynchronously so slow plugin cleanup cannot
		// delay reconnect. Skip cleanup if a replacement session already
		// won the race; the generation check makes a late callback unable
		// to close the new session's gate.
		if sender.IsConnected() || sender.SessionGeneration() != generation {
			return
		}
		if !plugins.CloseDevice(sender.ID(), generation) {
			return
		}
		// CloseDevice and the plugin callbacks are separate steps; re-check
		// so a session that won in between does not receive OnDisconnect
		// after its OnConnect.
		if sender.IsConnected() || sender.SessionGeneration() != generation {
			return
		}
		notifyPluginsDisconnected(plugins, sender)
		if sender.State() != device.StatePaired {
			return
		}
		if sender.ConnectionAge() >= config.Duration(opts.Reconnect.FlapThreshold) {
			sender.ResetReconnectAttempt()
		}
		if !sender.TryReconnect() {
			logger.Debug("auto-reconnect: already reconnecting, skipping",
				log.String("device_id", sender.ID()))
			return
		}
		btTarget := sender.BluetoothAddress() != "" && env.bluetoothAvailable()
		if sender.TransportKind() == transport.KindBluetooth && btTarget {
			go env.ReconnectBluetoothWithBackoff(ctx, sender)
			return
		}
		// A dropped LAN session is not proof that LAN is the only path: when
		// Bluetooth is explicitly preferred, start that loop directly.
		if btTarget && opts.Bluetooth.Prefer == "bluetooth" {
			go env.ReconnectBluetoothWithBackoff(ctx, sender)
			return
		}
		// Otherwise retry the last LAN address. Under the default "lan"
		// preference the loop falls back to Bluetooth after
		// bluetooth.lan_fallback_after if LAN never reconnects.
		lastIP := sender.LastIP()
		if lastIP == nil {
			if btTarget && opts.Bluetooth.Prefer != "last" {
				go env.ReconnectBluetoothWithBackoff(ctx, sender)
				return
			}
			sender.ReconnectDone()
			return
		}
		go env.ReconnectWithBackoff(ctx, sender, lastIP)
	}

	dev.Connect(ctx, conn, dispatch, onConnect, onDisconnect)
	// Persist the winning transport and its dial target so a restart does not
	// lose a Bluetooth address learned during this session.
	if env.requestSave != nil && dev.State() == device.StatePaired {
		env.requestSave()
	}
	if conn.Kind() == transport.KindBluetooth && opts.Bluetooth.Prefer == "lan" && !manualBluetooth {
		go env.probeLANAfterBluetooth(ctx, dev)
	}
	return nil
}

func notifyPluginsConnected(plugins *plugin.Registry, sender *device.Device) {
	if sender.State() == device.StatePaired {
		plugins.OnConnect(sender)
	}
}

func notifyPluginsDisconnected(plugins *plugin.Registry, sender *device.Device) {
	if sender.State() == device.StatePaired {
		plugins.OnDisconnect(sender)
	}
}
