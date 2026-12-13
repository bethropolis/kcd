//go:build darwin

package macbridge

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"github.com/bethropolis/kcd/internal/bluetooth/sdp"
	"github.com/bethropolis/kcd/internal/log"
)

// IncomingSupportVerified is defined in incoming.go so the gate policy can be
// tested without IOBluetooth.

const (
	// rfcommOpenTimeout bounds an outgoing open when the caller supplied no
	// deadline, so a wedged radio cannot pin a reconnect loop forever.
	rfcommOpenTimeout = 20 * time.Second
	// rfcommWriteTimeout bounds an asynchronous write that arrived with no
	// deadline. Without a bound, one lost IOBluetooth completion stalls the mux
	// writer goroutine for the life of the link and every channel on it.
	rfcommWriteTimeout = 10 * time.Second
	// channelCloseTimeout bounds the wait for rfcommChannelClosed after a
	// native close request. Observed close callbacks arrive in well under a
	// second; the bound keeps a lost callback from wedging reconnect forever.
	channelCloseTimeout = 3 * time.Second
	// basebandPageTimeout bounds the synchronous ACL create-connection call.
	// HCI page timeout uses 0.625 ms slots, so 16,000 slots are 10 seconds.
	basebandPageTimeout uint16 = 16000
)

var activeBridge atomic.Pointer[Bridge]

// Bridge owns the Objective-C delegate, the dedicated run loop, and the
// outgoing/incoming channel registries.
type Bridge struct {
	logger   log.Logger
	api      *runtimeAPI
	loop     Loop
	delegate objc.ID
	deliver  func(address string, raw net.Conn, incoming bool)

	callbacks *callbackTable
	claims    *AddressClaims

	dialGate *dialGate
	mu       sync.Mutex

	// Baseband seams, bound to the IOBluetooth runtime in Open so the
	// connect-first decision can be tested without a radio.
	deviceIsConnected func(objc.ID) bool
	// linkConnected and linkTeardown are the seams for refreshInheritedLink;
	// linkOwned records addresses whose ACL link this bridge opened or dialed over.
	linkConnected func(ctx context.Context, canonical string) (bool, error)
	linkTeardown  func(ctx context.Context, canonical string) error
	linkOwned     map[string]bool
	// powerCycled is set once the controller has powered off while this bridge
	// ran; see linkIsOwned.
	powerCycled bool
	// availabilityGen increments on each controller power-on transition;
	// refreshGen records the generation of an address's last inherited-link
	// teardown, bounding refresh to one teardown per generation.
	availabilityGen uint64
	refreshGen      map[string]uint64
	// power is the controller power watch state, created lazily by the first
	// subscription. powerRegister is its registration seam so tests can
	// substitute a fake for the native observers.
	power           atomic.Pointer[powerHub]
	powerRegister   func() (func(), error)
	basebandConnect func(objc.ID, uint16, bool) int32
	// closing tracks channels whose native close was requested but whose
	// close callback has not arrived yet, keyed by channel id. A new dial to
	// the same address waits on it: IOBluetooth completes opens serially per
	// device, so overlapping a closing channel makes the next open hang until
	// it times out. closingAddr maps each id to its peer so the wait can match
	// by address without consulting the installed-link maps.
	closing      map[uintptr]chan struct{}
	closingAddr  map[uintptr]string
	closeTimeout time.Duration
	// sdpChannel is the L2CAP channel to the peer's SDP server for the
	// in-flight own-SDP exchange; sdpData buffers a partial response PDU and
	// sdpRecords decodes the browse results across continuations.
	sdpChannel       objc.ID
	sdpData          []byte
	sdpRecords       *sdp.RecordDecoder
	sdpTxID          uint16
	sdpContinuations int
	// sdpWrote guards against writing the request twice when the stack
	// delivers more than one open completion for the same channel.
	sdpWrote bool
	// sdpOpened is set once the SDP channel's open completes. A channel that
	// never opened produces no closed callback, so closeSDPChannel must not
	// register a closing wait for it: the entry would block every later dial
	// to the address for the life of the bridge.
	sdpOpened bool
	// sdpPendingOpen holds the dial whose SDP succeeded but whose RFCOMM open
	// waits for the SDP L2CAP channel close callback. Overlapping the two
	// IOBluetooth operations on one device is what hangs the next open.
	sdpPendingOpen    *dialState
	sdpPendingChannel uint8
	sdpPendingID      uintptr

	closed         atomic.Bool
	dataBeforeGate atomic.Int64
	closeOnce      sync.Once
	writes         *writeRegistry
	conns          map[uintptr]*RFCOMMConn
	channels       map[uintptr]string
	devices        map[uintptr]uintptr
	early          *earlyData
	sdpDial        *dialState
	openDial       *dialState
	// retired holds abandoned dials whose device reference must not be released
	// while the run loop could still be using it. Close releases them.
	retired []*dialState

	incomingNotification uintptr
	serviceRecord        objc.ID
	serviceRecordHandle  uint32
}

// Open loads the frameworks, starts the run-loop thread, and registers the
// delegate. A missing framework or delegate encoding is a normal error.
func Open(logger log.Logger, deliver func(address string, raw net.Conn, incoming bool)) (*Bridge, error) {
	logProcessIdentity()
	if deliver == nil {
		deliver = func(string, net.Conn, bool) {}
	}
	api, err := loadRuntime()
	if err != nil {
		return nil, err
	}
	loop := newRunLoop(api)
	if err := loop.start(); err != nil {
		return nil, err
	}
	var delegate objc.ID
	var delegateErr error
	err = loop.PostWait(context.Background(), func() {
		delegate, delegateErr = newDelegateInstance(&api.cache)
	})
	if err != nil {
		_ = loop.Close()
		return nil, err
	}
	if delegateErr != nil {
		_ = loop.Close()
		return nil, delegateErr
	}
	bridge := &Bridge{
		logger:      logger,
		api:         api,
		loop:        loop,
		delegate:    delegate,
		deliver:     deliver,
		callbacks:   newCallbackTable(),
		claims:      NewAddressClaims(),
		dialGate:    newDialGate(),
		writes:      newWriteRegistry(),
		conns:       make(map[uintptr]*RFCOMMConn),
		channels:    make(map[uintptr]string),
		devices:     make(map[uintptr]uintptr),
		early:       newEarlyData(64 << 10),
		closing:     make(map[uintptr]chan struct{}),
		closingAddr: make(map[uintptr]string),

		closeTimeout: channelCloseTimeout,
	}
	bridge.deviceIsConnected = api.deviceConnected
	bridge.linkConnected = bridge.deviceConnectedOnLoop
	bridge.linkTeardown = bridge.TeardownAddress
	bridge.basebandConnect = api.openBasebandConnection
	if err := loop.PostWait(context.Background(), func() { logDelegateDiagnostics(&api.cache, api, logger) }); err != nil {
		logger.Warn("macbridge: delegate diagnostics unavailable", log.Error(err))
	}
	if !activeBridge.CompareAndSwap(nil, bridge) {
		_ = loop.Close()
		api.cache.release(delegate)
		return nil, fmt.Errorf("macbridge: another bridge is already open")
	}
	go func() {
		<-loop.Done()
		if bridge.closed.Load() {
			return
		}
		bridge.logger.Warn("macbridge: run loop stopped unexpectedly")
		_ = bridge.Close()
	}()
	return bridge, nil
}

// Probe reads the controller power state without starting the run loop or
// touching the paired-device list, so it never triggers the TCC prompt.
func Probe(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	api, err := loadRuntime()
	if err != nil {
		return err
	}
	if api.powerState == nil {
		return fmt.Errorf("%w: IOBluetoothPreferenceGetControllerPowerState", ErrCallbackUnavailable)
	}
	if api.powerState() == 0 {
		return ErrNotPowerOn
	}
	return nil
}

// Done reports bridge shutdown, including an unexpected run-loop exit. The
// platform watches it so Manager.Available does not stay true for a dead bridge.
func (b *Bridge) Done() <-chan struct{} { return b.loop.Done() }

// PowerState reports the measured controller power state.
func (b *Bridge) PowerState(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if b.api.powerState == nil {
		return false, fmt.Errorf("%w: IOBluetoothPreferenceGetControllerPowerState", ErrCallbackUnavailable)
	}
	return b.api.powerState() != 0, nil
}

// PairedDevices returns the OS-bonded device list. It runs on the bridge's
// Objective-C thread.
func (b *Bridge) PairedDevices(ctx context.Context) ([]PairedDevice, error) {
	if b.closed.Load() {
		return nil, ErrBridgeClosed
	}
	var devices []PairedDevice
	var listErr error
	err := b.loop.PostWait(ctx, func() {
		devices, listErr = b.api.pairedDevices()
	})
	if err != nil {
		return nil, err
	}
	return devices, listErr
}

// Dial opens the KDE Connect RFCOMM service to an OS-bonded device. It never
// returns a connection after ctx cancellation or bridge shutdown, and it always
// closes a connection that completes too late to be returned.
func (b *Bridge) Dial(ctx context.Context, canonical string) (net.Conn, error) {
	if _, err := CanonicalToDarwin(canonical, FormatColon); err != nil {
		return nil, err
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, rfcommOpenTimeout)
		defer cancel()
	}
	if b.closed.Load() {
		return nil, ErrBridgeClosed
	}
	if err := b.powerLossErr(); err != nil {
		return nil, fmt.Errorf("macbridge: dial %s: %w", canonical, err)
	}
	// SDP completion and RFCOMM open share one delegate, so new outgoing opens
	// are serialized. The gate is context-aware: a second dial must not wait
	// past its own deadline behind a wedged first attempt.
	if err := b.dialGate.acquire(ctx, b.loop.Done()); err != nil {
		return nil, fmt.Errorf("macbridge: dial %s: %w", canonical, err)
	}
	defer b.dialGate.release()
	if b.closed.Load() {
		return nil, ErrBridgeClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("macbridge: dial %s: %w", canonical, err)
	}
	// A previous link to this address may still be tearing down. Waiting here
	// (bounded by the caller's context) avoids an open that queues behind a
	// closing channel and then times out.
	if err := b.waitChannelClose(ctx, canonical); err != nil {
		return nil, fmt.Errorf("macbridge: dial %s: waiting for prior channel close: %w", canonical, err)
	}

	if err := b.refreshInheritedLink(ctx, canonical); err != nil {
		return nil, fmt.Errorf("macbridge: dial %s: %w", canonical, err)
	}
	b.logger.Debug("macbridge: dial start", log.String("address", canonical))
	dial := newDialState(ctx, canonical)
	if err := b.loop.PostBeforeRun(func() { b.startDial(dial) }); err != nil {
		return nil, err
	}
	conn, err := awaitDial(ctx, b.loop.Done(), dial, func() { b.cancelDial(dial) })
	if err != nil {
		// Give the native close callback a bounded chance to run before
		// returning: a reconnect must not overlap a still-closing channel.
		b.awaitChannelClose(canonical)
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("%w: %w", ErrDialTimeout, err)
		}
		b.logger.Debug("macbridge: dial failed",
			log.String("address", canonical), log.Error(err))
		// Ownership is deliberately kept: a dial can fail after this bridge
		// opened the link (for example the phone's KDE Connect service is not
		// registered), and that link stays up. Clearing ownership would make
		// the next attempt treat it as inherited and lock Bluetooth out.
		return nil, fmt.Errorf("macbridge: dial %s: %w", canonical, err)
	}
	b.setLinkOwned(canonical, true)
	b.logger.Debug("macbridge: dial delivered", log.String("address", canonical))
	return conn, nil
}

// dialStopped reports the first reason an attempt must not continue. It is
// checked before device lookup, SDP, and the RFCOMM open so cancellation does
// not start new radio work.
func (b *Bridge) dialStopped(dial *dialState) error {
	if b.closed.Load() {
		return ErrBridgeClosed
	}
	if err := b.powerLossErr(); err != nil {
		return err
	}
	if err := dial.contextErr(); err != nil {
		return err
	}
	if dial.isAbandoned() {
		return ErrBridgeClosed
	}
	return nil
}

// finishDial publishes an attempt outcome and releases any device retained for
// an attempt that never produced a link. A successful caller transfers the
// device into the channel registry before finishing.
func (b *Bridge) finishDial(dial *dialState, conn net.Conn, err error) {
	if conn == nil {
		b.releaseDialDevice(dial)
	}
	dial.finish(conn, err)
}

func (b *Bridge) releaseDialDevice(dial *dialState) {
	if device := objc.ID(dial.takeDevice()); device != 0 {
		b.api.cache.release(device)
	}
}

func (b *Bridge) startDial(dial *dialState) {
	if err := b.dialStopped(dial); err != nil {
		b.finishDial(dial, nil, err)
		return
	}
	device, err := b.api.deviceWithAddress(dial.canonical)
	if err != nil {
		b.logger.Debug("macbridge: dial device lookup failed",
			log.String("address", dial.canonical), log.Error(err))
		b.finishDial(dial, nil, err)
		return
	}
	b.logger.Debug("macbridge: dial device found", log.String("address", dial.canonical))
	// Candidate native behavior: deviceWithAddressString: returns a borrowed
	// object, so retain it until the link is installed and the channel device
	// cannot disappear mid-open.
	b.api.cache.retain(device)
	if !dial.setDevice(uintptr(device)) {
		b.api.cache.release(device)
		b.finishDial(dial, nil, ErrBridgeClosed)
		return
	}
	// A device object created from its address can report isPaired false for
	// a moment after a fast process restart while the OS bond list already
	// holds the bond (seen on hardware: listed=true, listed_paired=true,
	// isPaired=false). The bond list is the authority for the OS bond.
	bonded, err := b.deviceBonded(dial.canonical)
	if err != nil {
		b.finishDial(dial, nil, err)
		return
	}
	if !bonded {
		b.logger.Debug("macbridge: dial device is not OS-paired",
			log.String("address", dial.canonical))
		b.finishDial(dial, nil, fmt.Errorf("%w: %s", ErrNotPaired, dial.canonical))
		return
	}
	if err := b.ensureBaseband(dial, device); err != nil {
		b.finishDial(dial, nil, err)
		return
	}
	if err := b.dialStopped(dial); err != nil {
		b.finishDial(dial, nil, err)
		return
	}

	// macOS caches SDP records per device and keeps serving them after the
	// phone's RFCOMM channel changes (see SDP_API_REVIEW.md). Query the SDP
	// server directly over L2CAP PSM 1 instead of performSDPQuery:, which reads
	// that cache.
	b.beginSDP(dial)
	b.logger.Debug("macbridge: dial SDP L2CAP query start", log.String("address", dial.canonical))
	if err := b.openSDPChannel(dial.canonical, device); err != nil {
		b.clearSDPDial(dial)
		b.logger.Debug("macbridge: dial SDP L2CAP query failed",
			log.String("address", dial.canonical), log.Error(err))
		b.finishDial(dial, nil, err)
		return
	}
}

// deviceBonded reports whether canonical is in the OS paired-device list.
func (b *Bridge) deviceBonded(canonical string) (bool, error) {
	devices, err := b.api.pairedDevices()
	if err != nil {
		return false, fmt.Errorf("macbridge: read paired devices: %w", err)
	}
	for _, candidate := range devices {
		if candidate.Address == canonical {
			return candidate.Paired, nil
		}
	}
	return false, nil
}

// ensureBaseband establishes the ACL/baseband link when the device is not
// already connected. Native evidence shows SDP/open succeeds far more reliably
// on an existing link, while a disconnected start often times out. The selector
// is synchronous, so cancellation is checked before and after it, never
// expected to interrupt it.
func (b *Bridge) ensureBaseband(dial *dialState, device objc.ID) error {
	if b.deviceIsConnected(device) {
		// A link this bridge did not open (the OS or the phone brought it
		// up after the pre-dial refresh looked) hangs the SDP open for the
		// full dial budget, so fail now; the next attempt refreshes it.
		if !b.linkIsOwned(dial.canonical) {
			return fmt.Errorf("%w: %s", ErrLinkInherited, dial.canonical)
		}
		return nil
	}
	if err := b.dialStopped(dial); err != nil {
		return err
	}
	started := time.Now()
	status := b.basebandConnect(device, basebandPageTimeout, false)
	elapsed := time.Since(started)
	if err := b.dialStopped(dial); err != nil {
		b.logger.Debug("macbridge: dial baseband connect canceled after call",
			log.String("address", dial.canonical), log.Duration("elapsed", elapsed), log.String("status", iorReturnName(status)))
		return err
	}
	connected := b.deviceIsConnected(device)
	b.logger.Debug("macbridge: dial baseband connect",
		log.String("address", dial.canonical), log.String("status", iorReturnName(status)),
		log.Bool("connected", connected), log.Duration("elapsed", elapsed))
	if status != 0 || !connected {
		return fmt.Errorf("%w: IOReturn %d, connected=%t", ErrConnectFirst, status, connected)
	}
	b.setLinkOwned(dial.canonical, true)
	return nil
}

// beginSDP installs the one in-flight SDP owner and fails a previous dial that
// was still waiting on it. Only one own-SDP exchange runs at a time because its
// L2CAP channel and delegate callbacks are bridge-wide.
func (b *Bridge) beginSDP(dial *dialState) {
	b.mu.Lock()
	old := b.sdpDial
	b.sdpDial = dial
	b.mu.Unlock()
	if old != nil && old != dial {
		b.finishDial(old, nil, fmt.Errorf("macbridge: SDP query superseded"))
	}
}

// clearSDPDial releases dial's ownership and reports whether it was the owner.
func (b *Bridge) clearSDPDial(dial *dialState) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sdpDial != dial {
		return false
	}
	b.sdpDial = nil
	return true
}

func (b *Bridge) dialDeviceID(dial *dialState) objc.ID {
	dial.mu.Lock()
	defer dial.mu.Unlock()
	return objc.ID(dial.device)
}

// sdpMaxAttributeBytes matches the request shape the tested phone stacks
// answer: the server caps the response to its L2CAP MTU anyway.
const sdpMaxAttributeBytes uint16 = 0xFFFF

// openSDPChannel starts the own-SDP exchange by opening an L2CAP channel to the
// peer's SDP server. The request is written once the open completes.
func (b *Bridge) openSDPChannel(address string, device objc.ID) error {
	channel, status := b.api.openL2CAPChannel(device, sdpPSM, b.delegate)
	if channel != 0 {
		// The async open's channel object can be autoreleased before the
		// delegate callback, the same lifetime hazard fixed for RFCOMM. Hold it
		// until the exchange closes; handleL2CAPClosed releases the reference.
		b.api.cache.retain(channel)
		b.mu.Lock()
		b.sdpChannel = channel
		b.mu.Unlock()
		// The open does not complete until a data listener is registered; the
		// delegate argument alone is not enough (IOBluetoothL2CAPChannel.h).
		if setStatus := b.api.setL2CAPDelegate(channel, b.delegate); setStatus != 0 {
			b.closeSDPChannel(address)
			return fmt.Errorf("macbridge: register L2CAP SDP delegate: %s", iorReturnName(setStatus))
		}
	}
	if status != 0 {
		// The open can hand back a channel together with an error; close it so
		// it cannot poison the next attempt.
		b.closeSDPChannel(address)
		return fmt.Errorf("macbridge: open L2CAP SDP channel: %s", iorReturnName(status))
	}
	if channel == 0 {
		return fmt.Errorf("%w: L2CAP SDP open returned no channel", ErrCallbackUnavailable)
	}
	b.mu.Lock()
	b.sdpData = nil
	b.sdpRecords = &sdp.RecordDecoder{}
	b.sdpContinuations = 0
	b.sdpWrote = false
	b.sdpOpened = false
	b.sdpTxID++
	b.mu.Unlock()
	return nil
}

// writeSDPRequest encodes and asynchronously writes one ServiceSearchAttribute
// request. The request buffer stays registered until its write completion.
func (b *Bridge) writeSDPRequest(txID uint16, continuation []byte) error {
	encoded, err := sdp.BrowseServicesRequest(txID, sdpMaxAttributeBytes, continuation)
	if err != nil {
		return err
	}
	b.logger.Debug("macbridge: SDP request",
		log.Int("bytes", len(encoded)), log.Int("continuation", len(continuation)))
	request := newWriteRequest(encoded)
	id, ok := b.writes.add(request)
	if !ok {
		return ErrBridgeClosed
	}
	b.mu.Lock()
	channel := b.sdpChannel
	b.mu.Unlock()
	if channel == 0 {
		b.writes.discard(id)
		return ErrBridgeClosed
	}
	if status := b.api.writeL2CAP(channel, request.data, uintptr(id)); status != 0 {
		b.writes.discard(id)
		return fmt.Errorf("macbridge: L2CAP SDP write: IOReturn %d", status)
	}
	// The radio may still read the buffer after writeAsync returns; keep it
	// until the write completion or bridge shutdown.
	b.writes.retire(id)
	return nil
}

func (b *Bridge) handleL2CAPOpenComplete(channel objc.ID, status int32) {
	b.mu.Lock()
	dial := b.sdpDial
	expected := b.sdpChannel
	txID := b.sdpTxID
	duplicate := b.sdpWrote
	if dial != nil && expected != 0 && channel == expected {
		b.sdpWrote = true
		if status == 0 {
			b.sdpOpened = true
		}
	}
	b.mu.Unlock()
	if dial == nil || expected == 0 || channel != expected || duplicate {
		b.logger.Debug("macbridge: L2CAP SDP open ignored",
			log.Bool("channel", channel != 0), log.Int("status", int(status)))
		return
	}
	b.logger.Debug("macbridge: SDP L2CAP open complete", log.Int("status", int(status)))
	if status != 0 {
		b.failSDP(dial, fmt.Errorf("macbridge: L2CAP SDP open status %d", status))
		return
	}
	if err := b.writeSDPRequest(txID, nil); err != nil {
		b.failSDP(dial, err)
	}
}

// splitSDPPDU cuts one complete SDP PDU (5-byte header plus its parameter
// length) from L2CAP callback bytes. It returns nil until the PDU is whole.
func splitSDPPDU(buf []byte) (pdu, rest []byte) {
	if len(buf) < 5 {
		return nil, buf
	}
	total := 5 + int(binary.BigEndian.Uint16(buf[3:5]))
	if total > sdp.MaxResponseBytes || len(buf) < total {
		return nil, buf
	}
	// Copy: the caller keeps rest in a buffer that later callbacks append to.
	return append([]byte(nil), buf[:total]...), append([]byte(nil), buf[total:]...)
}

func (b *Bridge) handleL2CAPData(channel objc.ID, data []byte) {
	b.mu.Lock()
	dial := b.sdpDial
	if dial == nil || channel != b.sdpChannel {
		b.mu.Unlock()
		return
	}
	if len(b.sdpData)+len(data) > sdp.MaxResponseBytes {
		b.mu.Unlock()
		b.failSDP(dial, fmt.Errorf("%w: SDP response exceeds %d bytes", ErrCallbackUnavailable, sdp.MaxResponseBytes))
		return
	}
	b.sdpData = append(b.sdpData, data...)
	pdu, rest := splitSDPPDU(b.sdpData)
	if pdu == nil {
		b.mu.Unlock()
		return
	}
	b.sdpData = rest
	txID := b.sdpTxID
	b.mu.Unlock()
	b.handleSDPResponse(dial, txID, pdu)
}

func (b *Bridge) handleSDPResponse(dial *dialState, txID uint16, pdu []byte) {
	if err := b.dialStopped(dial); err != nil {
		b.failSDP(dial, err)
		return
	}
	response, err := sdp.DecodeServiceSearchAttributeResponse(pdu)
	if err != nil {
		b.logger.Debug("macbridge: SDP response rejected",
			log.Int("pdu_id", int(pdu[0])), log.Int("bytes", len(pdu)), log.Error(err))
		b.failSDP(dial, err)
		return
	}
	b.logger.Debug("macbridge: SDP response",
		log.Int("attributes", len(response.Attributes)),
		log.Int("continuation", len(response.ContinuationState)))
	if response.TransactionID != txID {
		b.failSDP(dial, fmt.Errorf("%w: response %d, request %d", sdp.ErrTransaction, response.TransactionID, txID))
		return
	}
	b.mu.Lock()
	if b.sdpDial != dial || b.sdpRecords == nil {
		b.mu.Unlock()
		return
	}
	if err := b.sdpRecords.Feed(response.Attributes); err != nil {
		b.mu.Unlock()
		b.failSDP(dial, err)
		return
	}
	continuations := b.sdpContinuations
	b.sdpContinuations++
	b.mu.Unlock()

	if len(response.ContinuationState) > 0 {
		if continuations >= sdp.MaxContinuations {
			b.failSDP(dial, fmt.Errorf("%w: more than %d continuation states", sdp.ErrContinuation, sdp.MaxContinuations))
			return
		}
		if err := b.writeSDPRequest(txID, response.ContinuationState); err != nil {
			b.failSDP(dial, err)
		}
		return
	}
	uuid, err := serviceUUIDBytes()
	if err != nil {
		b.failSDP(dial, err)
		return
	}
	b.mu.Lock()
	decoder := b.sdpRecords
	b.mu.Unlock()
	channel, err := decoder.FindRFCOMMService(uuid)
	b.logSDPCompletion(0, time.Since(dial.started), err == nil, channel)
	if err != nil {
		if errors.Is(err, sdp.ErrNoService) {
			err = fmt.Errorf("%w: enable Bluetooth in KDE Connect on the phone", ErrNoService)
		}
		b.failSDP(dial, err)
		return
	}
	b.logger.Debug("macbridge: dial SDP resolved service",
		log.String("address", dial.canonical), log.Int("channel", int(channel)))
	b.mu.Lock()
	pendingID := uintptr(b.sdpChannel)
	b.sdpPendingOpen = dial
	b.sdpPendingChannel = channel
	b.sdpPendingID = pendingID
	b.mu.Unlock()
	b.closeSDPChannel(dial.canonical)
	b.clearSDPDial(dial)
	// openChannel runs from handleL2CAPClosed once the SDP channel is really
	// closed; starting RFCOMM earlier overlaps two IOBluetooth operations on
	// the same device and hangs the open.
}

// failSDP tears down the exchange and publishes the error to the dialing caller.
func (b *Bridge) failSDP(dial *dialState, err error) {
	b.closeSDPChannel(dial.canonical)
	b.clearSDPDial(dial)
	b.finishDial(dial, nil, err)
}

// closeSDPChannel requests the native close of the SDP L2CAP channel and
// registers it with the close-wait set so a same-address dial cannot overlap
// it. The retain taken at open is released by handleL2CAPClosed.
func (b *Bridge) closeSDPChannel(address string) {
	b.mu.Lock()
	channel := b.sdpChannel
	opened := b.sdpOpened
	b.sdpChannel = 0
	b.sdpOpened = false
	b.sdpData = nil
	b.sdpRecords = nil
	if channel != 0 && opened {
		id := uintptr(channel)
		if b.closing[id] == nil {
			b.closing[id] = make(chan struct{})
		}
		b.closingAddr[id] = address
	}
	b.mu.Unlock()
	if channel != 0 {
		b.api.closeL2CAPChannel(channel)
	}
}

// handleL2CAPClosed completes a tracked SDP close and releases the open-time
// retain. An unexpected close fails the exchange instead of leaving it waiting.
func (b *Bridge) handleL2CAPClosed(channel objc.ID) {
	id := uintptr(channel)
	b.mu.Lock()
	dial := b.sdpDial
	wasActive := channel != 0 && b.sdpChannel == channel
	if wasActive {
		b.sdpChannel = 0
		b.sdpOpened = false
		b.sdpData = nil
		b.sdpRecords = nil
	}
	done := b.closing[id]
	delete(b.closing, id)
	delete(b.closingAddr, id)
	var pending *dialState
	var pendingChannel uint8
	if !wasActive && b.sdpPendingID == id {
		pending = b.sdpPendingOpen
		pendingChannel = b.sdpPendingChannel
		b.sdpPendingOpen = nil
		b.sdpPendingID = 0
	}
	b.mu.Unlock()
	if done != nil {
		close(done)
	}
	b.api.cache.release(channel)
	if wasActive && dial != nil {
		b.failSDP(dial, io.EOF)
		return
	}
	if pending != nil {
		b.openChannel(pending, b.dialDeviceID(pending), pendingChannel)
	}
}

func (b *Bridge) openChannel(dial *dialState, device objc.ID, channelID uint8) {
	if err := b.dialStopped(dial); err != nil {
		b.finishDial(dial, nil, err)
		return
	}
	b.mu.Lock()
	if b.openDial != nil {
		b.mu.Unlock()
		b.finishDial(dial, nil, fmt.Errorf("macbridge: another RFCOMM open is pending"))
		return
	}
	b.openDial = dial
	b.mu.Unlock()

	b.logger.Debug("macbridge: dial RFCOMM open start",
		log.String("address", dial.canonical), log.Int("channel", int(channelID)))
	channel, err := b.api.openRFCOMMChannel(device, channelID, b.delegate)
	if err != nil {
		b.clearOpenDial(dial)
		b.logger.Debug("macbridge: dial RFCOMM open call failed",
			log.String("address", dial.canonical), log.Error(err))
		b.finishDial(dial, nil, err)
		return
	}
	b.logger.Debug("macbridge: dial RFCOMM open returned",
		log.String("address", dial.canonical), log.Bool("channel", channel != 0))
	if channel != 0 {
		// openRFCOMMChannelAsync returns an autoreleased channel object. Hold
		// it until the callback (or cancellation) so the delegate is not lost
		// to an autorelease-pool drain.
		b.api.cache.retain(channel)
		dial.setChannel(uintptr(channel))
	}
}

func (b *Bridge) clearOpenDial(dial *dialState) {
	b.mu.Lock()
	if b.openDial == dial {
		b.openDial = nil
	}
	b.mu.Unlock()
}

func (b *Bridge) handleOpenComplete(channel objc.ID, status int32) {
	b.logger.Debug("macbridge: RFCOMM open callback",
		log.Int("status", int(status)), log.Bool("channel", channel != 0))
	b.mu.Lock()
	dial := b.openDial
	b.openDial = nil
	b.mu.Unlock()
	bufferedChannel := uintptr(0)
	if dial != nil {
		bufferedChannel = dial.channelID()
		defer func() {
			if bufferedChannel != 0 {
				b.early.Drop(bufferedChannel)
			}
		}()
		// Release the open-time channel retain unless ownership is transferred
		// to the RFCOMMConn below.
		defer func() {
			if ch := objc.ID(dial.takeChannel()); ch != 0 {
				b.api.cache.release(ch)
			}
		}()
	}
	if b.closed.Load() {
		// A channel can complete during shutdown after the pending dial was
		// abandoned; close it instead of installing it.
		if dial != nil {
			b.finishDial(dial, nil, ErrBridgeClosed)
		}
		if channel != 0 {
			b.api.closeChannel(channel)
		}
		return
	}
	if dial == nil {
		if channel != 0 {
			b.api.closeChannel(channel)
		}
		return
	}
	b.logger.Debug("macbridge: dial RFCOMM open complete",
		log.String("address", dial.canonical), log.Int("status", int(status)),
		log.Bool("channel", channel != 0))
	if status != 0 {
		if channel != 0 {
			b.api.closeChannel(channel)
		}
		b.finishDial(dial, nil, fmt.Errorf("macbridge: RFCOMM open status %d", status))
		return
	}
	if channel == 0 {
		b.finishDial(dial, nil, fmt.Errorf("%w: RFCOMM open returned no channel", ErrCallbackUnavailable))
		return
	}
	if err := b.dialStopped(dial); err != nil {
		b.api.closeChannel(channel)
		b.finishDial(dial, nil, err)
		return
	}
	dial.setChannel(uintptr(channel))

	peerDevice := b.api.channelDevice(channel)
	address, err := b.api.deviceAddress(peerDevice)
	if err != nil {
		b.api.closeChannel(channel)
		b.finishDial(dial, nil, err)
		return
	}
	if address != dial.canonical {
		b.api.closeChannel(channel)
		b.finishDial(dial, nil, fmt.Errorf("macbridge: opened channel for %s, want %s", address, dial.canonical))
		return
	}
	mtu, err := b.api.channelMTU(channel)
	if err != nil {
		b.api.closeChannel(channel)
		b.finishDial(dial, nil, err)
		return
	}
	switch b.claims.Claim(dial.canonical, uintptr(channel)) {
	case ClaimAccepted, ClaimSameChannel:
	case ClaimSuperseded:
		b.api.closeChannel(channel)
		b.finishDial(dial, nil, fmt.Errorf("%w: %s", ErrIncomingDuplicate, dial.canonical))
		return
	}

	device := objc.ID(dial.takeDevice())
	// Take the open-time retain; newChannelConn retains its own reference.
	pre := objc.ID(dial.takeChannel())
	if pre != 0 {
		channel = pre
	}
	raw, err := b.newChannelConn(channel, mtu, dial.canonical, device)
	if pre != 0 {
		b.api.cache.release(pre)
	}
	if err != nil {
		b.claims.Release(dial.canonical, uintptr(channel))
		b.api.closeChannel(channel)
		b.finishDial(dial, nil, err)
		return
	}
	if err := b.dialStopped(dial); err != nil {
		// Shutdown or cancellation began after the pending-dial sweep. Install
		// nothing; close the channel and let forgetChannel release the device
		// and channel refs.
		_ = raw.Close()
		b.forgetChannel(uintptr(channel))
		b.finishDial(dial, nil, err)
		return
	}
	b.finishDial(dial, raw, nil)
}

// newChannelConn takes ownership of device and the channel reference. On error
// it releases whatever it stored before returning.
func (b *Bridge) newChannelConn(channel objc.ID, mtu int, address string, device objc.ID) (*RFCOMMConn, error) {
	platformChannel := &darwinChannel{bridge: b, id: uintptr(channel), mtu: mtu}
	conn, err := NewRFCOMMConn(platformChannel, mtu, address)
	if err != nil {
		if device != 0 {
			b.api.cache.release(device)
		}
		return nil, err
	}
	id := uintptr(channel)
	// Candidate native behavior: hold the opened channel object for the link's
	// life so a delegate callback cannot race an autorelease pool drain. The
	// exact ownership of openRFCOMMChannelAsync:withChannelID:delegate: still
	// needs native confirmation.
	b.api.cache.retain(channel)
	b.mu.Lock()
	b.conns[id] = conn
	b.channels[id] = address
	b.devices[id] = uintptr(device)
	b.mu.Unlock()
	if err := b.callbacks.register(id, func(data []byte) {
		_ = conn.Push(data)
	}); err != nil {
		b.forgetChannel(id)
		return nil, err
	}
	if early := b.early.Take(id); len(early) > 0 {
		b.logger.Debug("macbridge: delivering buffered pre-open data",
			log.Int("length", len(early)))
		if err := conn.Push(early); err != nil {
			b.forgetChannel(id)
			return nil, err
		}
	}
	return conn, nil
}

func (b *Bridge) forgetChannel(id uintptr) bool {
	b.callbacks.unregister(id)
	b.early.Drop(id)
	b.mu.Lock()
	address, device, known := dropChannel(b.conns, b.channels, b.devices, id)
	closeWait := b.closing[id]
	delete(b.closing, id)
	delete(b.closingAddr, id)
	b.mu.Unlock()
	if closeWait != nil {
		// Wake a same-address dial waiting for this native close.
		close(closeWait)
	}
	if known {
		b.api.cache.release(objc.ID(id))
	}
	if device != 0 {
		b.api.cache.release(objc.ID(device))
	}
	if address != "" {
		b.claims.Release(address, id)
	}
	return known
}

// channelKnown reports whether id is still a retained, live channel. After
// rfcommChannelClosed runs, forgetChannel releases the object and IOBluetooth
// may free it, so messaging it afterwards crashes the process (seen when a
// controller power-off closed the channel just before the link's own close).
func (b *Bridge) channelKnown(id uintptr) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, known := b.channels[id]
	return known
}

// closeIfKnown runs closeFn only while id is still retained. It must run on
// the run-loop thread, the same thread that processes channel-closed
// callbacks, so the check cannot race forgetChannel.
func (b *Bridge) closeIfKnown(id uintptr, closeFn func(objc.ID)) bool {
	if !b.channelKnown(id) {
		return false
	}
	closeFn(objc.ID(id))
	return true
}

// beginChannelClose registers a pending native close for a known channel. It
// returns nil when the channel is already forgotten (its close callback ran),
// so the caller does not wait for an event that already happened. The entry is
// cleared by forgetChannel.
func (b *Bridge) beginChannelClose(id uintptr, address string) chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, known := b.channels[id]; !known {
		return nil
	}
	if existing := b.closing[id]; existing != nil {
		return existing
	}
	done := make(chan struct{})
	b.closing[id] = done
	b.closingAddr[id] = address
	return done
}

// clearChannelClose drops a registration whose close was never posted.
func (b *Bridge) clearChannelClose(id uintptr) {
	b.mu.Lock()
	delete(b.closing, id)
	delete(b.closingAddr, id)
	b.mu.Unlock()
}

// waitChannelClose blocks until a prior channel to address finished closing.
// Starting SDP/open while IOBluetooth is still tearing down the previous
// channel makes the new open time out.
func (b *Bridge) waitChannelClose(ctx context.Context, address string) error {
	for {
		b.mu.Lock()
		var closeWait chan struct{}
		for id, channelAddress := range b.closingAddr {
			if channelAddress != address {
				continue
			}
			if pending := b.closing[id]; pending != nil {
				closeWait = pending
				break
			}
		}
		b.mu.Unlock()
		if closeWait == nil {
			return nil
		}
		select {
		case <-closeWait:
		case <-ctx.Done():
			return ctx.Err()
		case <-b.loop.Done():
			return ErrBridgeClosed
		}
	}
}

// awaitChannelClose waits, bounded, for a pending native close of address.
// The error is only diagnostic: the dial error is already the real failure.
func (b *Bridge) awaitChannelClose(address string) {
	ctx, cancel := context.WithTimeout(context.Background(), b.closeTimeout)
	defer cancel()
	if err := b.waitChannelClose(ctx, address); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		b.logger.Debug("macbridge: close wait ended",
			log.String("address", address), log.Error(err))
	}
}

func (b *Bridge) handleData(channel objc.ID, data []byte) {
	id := uintptr(channel)
	if b.callbacks.dispatch(id, data) {
		return
	}
	// The peer may send its mux preamble as soon as RFCOMM opens, before
	// handleOpenComplete has registered the channel's data sink.
	if b.bufferEarlyData(id, data) {
		return
	}
	// Data for an unknown channel remains a fatal ordering violation.
	count := b.dataBeforeGate.Add(1)
	if count == 1 || count%100 == 0 {
		b.logger.Warn("macbridge: data before bond gate",
			log.Int64("count", count), log.Uint64("channel", uint64(id)))
	}
	b.api.closeChannel(channel)
}

func (b *Bridge) bufferEarlyData(id uintptr, data []byte) bool {
	b.mu.Lock()
	dial := b.openDial
	b.mu.Unlock()
	if dial == nil || dial.channelID() != id {
		return false
	}
	if err := b.early.Add(id, data); err != nil {
		b.logger.Warn("macbridge: pre-open data overflow",
			log.Uint64("channel", uint64(id)), log.Error(err))
		return false
	}
	b.logger.Debug("macbridge: buffered pre-open data",
		log.Uint64("channel", uint64(id)), log.Int("length", len(data)))
	return true
}

func (b *Bridge) handleBadData(channel objc.ID) {
	id := uintptr(channel)
	b.mu.Lock()
	conn := b.conns[id]
	b.mu.Unlock()
	// Forget the channel before failing the connection: its own close path must
	// not leave a stale claim, callback, or retained ObjC object behind.
	b.forgetChannel(id)
	if conn != nil {
		conn.Fail(ErrQueueOverflow)
	}
	b.api.closeChannel(channel)
}

func (b *Bridge) handleChannelClosed(channel objc.ID) {
	id := uintptr(channel)
	b.mu.Lock()
	conn := b.conns[id]
	b.mu.Unlock()
	if conn != nil {
		conn.Fail(io.EOF)
	}
	b.forgetChannel(id)
}

func (b *Bridge) handleWriteComplete(refcon uintptr, status int32) {
	b.writes.complete(uint64(refcon), status)
}

func (b *Bridge) cancelDial(dial *dialState) {
	if conn, ok := dial.abandon(); ok && conn != nil {
		_ = conn.Close()
	}
	// Run-loop handlers may still hold the retained device, so release it only
	// from a job that runs after them. If the loop is gone, cleanup is safe
	// inline; if its queue is full, keep the dial until Close can release it.
	if err := b.loop.Post(func() { b.cleanupDial(dial) }); err == nil {
		return
	}
	select {
	case <-b.loop.Done():
		b.cleanupDial(dial)
	default:
		b.closeDialChannel(dial)
		b.retireDial(dial)
	}
}

func (b *Bridge) retireDial(dial *dialState) {
	b.mu.Lock()
	b.retired = append(b.retired, dial)
	b.mu.Unlock()
}

func (b *Bridge) cleanupDial(dial *dialState) {
	b.mu.Lock()
	if b.sdpPendingOpen == dial {
		b.sdpPendingOpen = nil
		b.sdpPendingID = 0
	}
	b.mu.Unlock()
	b.closeDialChannel(dial)
	b.releaseDialDevice(dial)
}

func (b *Bridge) closeDialChannel(dial *dialState) {
	if b.clearSDPDial(dial) {
		b.closeSDPChannel(dial.canonical)
	}
	b.clearOpenDial(dial)
	if channel := objc.ID(dial.takeChannel()); channel != 0 {
		known := b.forgetChannel(uintptr(channel))
		b.api.closeChannel(channel)
		if !known {
			// Not an installed link; drop the open-time retain.
			b.api.cache.release(channel)
		}
	}
}

func (b *Bridge) releaseRetiredDials() {
	b.mu.Lock()
	retired := b.retired
	b.retired = nil
	b.mu.Unlock()
	for _, dial := range retired {
		b.releaseDialDevice(dial)
	}
}

// EnableIncoming publishes the incoming RFCOMM service only after native
// evidence proves both the bond ordering and the SDP dictionary shape.
func (b *Bridge) EnableIncoming(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.closed.Load() {
		return ErrBridgeClosed
	}
	if err := incomingGate(IncomingSupportVerified); err != nil {
		return err
	}
	return b.publishIncoming(ctx)
}

// DisableIncoming removes any published service and incoming notification. It
// is idempotent; a second call after a successful removal is a no-op.
func (b *Bridge) DisableIncoming(ctx context.Context) error {
	b.mu.Lock()
	published := b.incomingNotification != 0 || b.serviceRecord != 0
	b.mu.Unlock()
	if !published {
		return nil
	}
	return b.loop.PostWait(ctx, func() {
		b.removePublished()
	})
}

// publishIncoming is the candidate SDP publication path. It is reachable only
// after IncomingSupportVerified changes because the dictionary keys, the
// assigned channel handshake, and notification ordering are still unverified.
func (b *Bridge) publishIncoming(ctx context.Context) error {
	var publishErr error
	if err := b.loop.PostWait(ctx, func() {
		publishErr = b.publishIncomingOnLoop()
	}); err != nil {
		return err
	}
	return publishErr
}

// publishIncomingOnLoop runs on the bridge's Objective-C thread. It removes any
// stale publication before adding a record so a failed re-register cannot leave
// a duplicate service that Android might select.
func (b *Bridge) publishIncomingOnLoop() error {
	if b.closed.Load() {
		return ErrBridgeClosed
	}
	b.mu.Lock()
	published := b.serviceRecord != 0 && b.incomingNotification != 0
	b.mu.Unlock()
	if published {
		return nil
	}
	b.removePublished()
	if b.api.addService == nil {
		return fmt.Errorf("%w: IOBluetoothAddServiceDict", ErrCallbackUnavailable)
	}

	dictionary, err := b.api.incomingServiceDictionary()
	if err != nil {
		return err
	}
	var record uintptr
	if status := b.api.addService(uintptr(dictionary), &record); status != 0 {
		return fmt.Errorf("macbridge: add SDP service: IOReturn %d", status)
	}
	if record == 0 {
		return fmt.Errorf("%w: add SDP service returned no record", ErrCallbackUnavailable)
	}
	// Candidate native behavior: keep the record alive for the publication's
	// life; removePublished releases this reference.
	b.api.cache.retain(objc.ID(record))
	// Read the handle before the channel so a later failure can remove the
	// record; removal is by handle, not by record pointer.
	handle, err := b.api.serviceRecordHandle(objc.ID(record))
	if err != nil {
		b.discardService(objc.ID(record), 0)
		return err
	}
	channelID, err := b.api.rfcommChannelID(objc.ID(record))
	if err != nil {
		b.discardService(objc.ID(record), handle)
		return err
	}
	selector, err := b.api.cache.sel(incomingNotificationSelector)
	if err != nil {
		b.discardService(objc.ID(record), handle)
		return err
	}
	notification, err := b.api.registerChannelNotifications(b.delegate, selector, channelID)
	if err != nil {
		b.discardService(objc.ID(record), handle)
		return err
	}

	b.mu.Lock()
	if b.closed.Load() {
		b.mu.Unlock()
		b.api.cache.sendVoid(objc.ID(notification), "unregister")
		b.discardService(objc.ID(record), handle)
		return ErrBridgeClosed
	}
	b.serviceRecord = objc.ID(record)
	b.serviceRecordHandle = handle
	b.incomingNotification = notification
	b.mu.Unlock()
	b.logger.Info("macbridge: incoming RFCOMM service published",
		log.Int("channel", int(channelID)))
	return nil
}

// discardService rolls back a record that was never published. It must run on
// the bridge's run-loop thread.
func (b *Bridge) discardService(record objc.ID, handle uint32) {
	if record == 0 {
		return
	}
	if handle != 0 && b.api.removeService != nil {
		_ = b.api.removeService(handle)
	}
	b.api.cache.release(record)
}

// removePublished unregisters the notification and removes the SDP record. It
// must run on the bridge's run-loop thread and is safe to call when nothing is
// published.
func (b *Bridge) removePublished() {
	b.mu.Lock()
	notification := b.incomingNotification
	record := b.serviceRecord
	handle := b.serviceRecordHandle
	b.incomingNotification = 0
	b.serviceRecord = 0
	b.serviceRecordHandle = 0
	b.mu.Unlock()

	if notification != 0 {
		b.api.cache.sendVoid(objc.ID(notification), "unregister")
	}
	if record != 0 && handle != 0 && b.api.removeService != nil {
		_ = b.api.removeService(handle)
	}
	if record != 0 {
		b.api.cache.release(record)
	}
}

func (b *Bridge) handleIncomingChannel(channel objc.ID) {
	id := uintptr(channel)
	_, err := RunIncomingFlow(IncomingFlow{
		ChannelID: id,
		Closed:    func() bool { return b.closed.Load() },
		Device: func() uintptr {
			return uintptr(b.api.channelDevice(channel))
		},
		Address: func(device uintptr) (string, error) {
			return b.api.deviceAddress(objc.ID(device))
		},
		Bonded: func(device uintptr) bool {
			return b.api.devicePaired(objc.ID(device))
		},
		Claim: func(address string, id uintptr) ClaimResult {
			return b.claims.Claim(address, id)
		},
		Release: func(address string, id uintptr) {
			b.claims.Release(address, id)
		},
		MTU: func() (int, error) { return b.api.channelMTU(channel) },
		Accept: func(address string, device uintptr, mtu int) error {
			if b.closed.Load() {
				return ErrBridgeClosed
			}
			// The bond gate and claim have passed. Only now attach the
			// delegate that can receive data, so a data callback cannot
			// precede the trust decision.
			b.api.cache.sendVoid(channel, "setDelegate:", b.delegate)
			// Candidate native behavior: hold the device for the link's life;
			// newChannelConn takes ownership and releases it on any failure.
			b.api.cache.retain(objc.ID(device))
			conn, err := b.newChannelConn(channel, mtu, address, objc.ID(device))
			if err != nil {
				return err
			}
			go func() {
				if b.closed.Load() {
					_ = conn.Close()
					return
				}
				b.deliver(address, conn, true)
			}()
			return nil
		},
		Close: func() { b.api.closeChannel(channel) },
	})
	if err != nil {
		b.logger.Debug("macbridge: incoming channel rejected", log.String("error", err.Error()))
	}
}

func (b *Bridge) startAsyncWrite(id uint64, channel uintptr, request *writeRequest) {
	if b.closed.Load() {
		b.writes.fail(id, ErrBridgeClosed)
		return
	}
	if len(request.data) == 0 {
		b.completeWrite(id, 0)
		return
	}
	if !b.channelKnown(channel) {
		b.writes.fail(id, net.ErrClosed)
		return
	}
	status := b.api.cache.sendInt32(objc.ID(channel), "writeAsync:length:refcon:",
		unsafe.Pointer(&request.data[0]), uint16(len(request.data)), uintptr(id))
	if status != 0 {
		b.completeWrite(id, status)
	}
}

func (b *Bridge) completeWrite(id uint64, status int32) {
	b.writes.complete(id, status)
}

// Close stops the run loop with a bounded wait. No callback can run after it
// returns because the loop is stopped and the callback table is closed.
func (b *Bridge) Close() error {
	b.closeOnce.Do(func() {
		b.closed.Store(true)
		activeBridge.CompareAndSwap(b, nil)
		// Wake blocked writes before tearing down the loop; their callbacks may
		// never arrive once the radio or run loop is gone.
		b.writes.close(net.ErrClosed)
		sdpChannel, dialChannels := b.cancelPendingDials()

		b.mu.Lock()
		conns := make([]*RFCOMMConn, 0, len(b.conns))
		for _, conn := range b.conns {
			conns = append(conns, conn)
		}
		channels := make([]uintptr, 0, len(b.channels))
		for id := range b.channels {
			channels = append(channels, id)
		}
		notification := b.incomingNotification
		record := b.serviceRecord
		handle := b.serviceRecordHandle
		b.incomingNotification = 0
		b.serviceRecord = 0
		b.serviceRecordHandle = 0
		b.mu.Unlock()

		for _, conn := range conns {
			_ = conn.Close()
		}

		// Native closes owed to cancelled pending dials. They run inside the
		// loop job below while the loop lives; only a dead loop gets the
		// inline cleanup cancelDial already falls back to.
		closePendingNative := func() {
			for _, channel := range dialChannels {
				b.api.closeChannel(channel)
			}
			if sdpChannel != 0 {
				b.api.closeL2CAPChannel(sdpChannel)
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		select {
		case <-b.loop.Done():
			closePendingNative()
		default:
			// Register every channel close before requesting it so the wait
			// below can observe the native close callbacks. Forgetting a
			// channel before its callback leaves a stale DLC in bluetoothd and
			// the next open hangs until the radio is cycled.
			b.mu.Lock()
			for _, id := range channels {
				if b.closing[id] == nil {
					b.closing[id] = make(chan struct{})
				}
			}
			waits := make([]chan struct{}, 0, len(b.closing))
			for _, wait := range b.closing {
				waits = append(waits, wait)
			}
			b.mu.Unlock()

			_ = b.loop.Post(func() {
				closePendingNative()
				for _, id := range channels {
					b.api.closeChannel(objc.ID(id))
				}
				if notification != 0 {
					b.api.cache.sendVoid(objc.ID(notification), "unregister")
				}
				if record != 0 && handle != 0 && b.api.removeService != nil {
					b.api.removeService(handle)
				}
				// Remove the power observers while still on the loop thread,
				// before the delegate below can be released.
				b.stopPowerWatch()
			})
			for _, wait := range waits {
				select {
				case <-wait:
				case <-ctx.Done():
				case <-b.loop.Done():
				}
			}
		}
		cancel()

		if err := b.loop.Close(); err != nil {
			b.logger.Warn("macbridge: run loop shutdown", log.Error(err))
		} else {
			// The notification centre does not retain its observer, so the
			// power registration must be gone before the delegate release.
			b.stopPowerWatch()
			b.api.cache.release(b.delegate)
			// The loop is stopped, so the record cannot be in use. Release the
			// reference retained when it was published; if the loop did not
			// stop, leaking is safer than a use-after-free during shutdown.
			if record != 0 {
				b.api.cache.release(record)
			}
		}
		// The loop can no longer touch a retained device, so it is safe to drop
		// references left by canceled dials and links. Re-scan the maps because
		// a callback already running during Close may have installed a link
		// after the first snapshot.
		select {
		case <-b.loop.Done():
			b.releaseRetiredDials()
			b.writes.dropRetired()
			b.mu.Lock()
			lateConns := make([]*RFCOMMConn, 0, len(b.conns))
			for _, conn := range b.conns {
				lateConns = append(lateConns, conn)
			}
			lateChannels := make([]uintptr, 0, len(b.channels))
			for id := range b.channels {
				lateChannels = append(lateChannels, id)
			}
			b.mu.Unlock()
			for _, conn := range lateConns {
				_ = conn.Close()
			}
			for _, id := range lateChannels {
				b.api.closeChannel(objc.ID(id))
				b.forgetChannel(id)
			}
		default:
		}
		b.callbacks.close()
		b.claims.Close()
	})
	return nil
}

// cancelPendingDials fails any attempt still waiting on SDP or RFCOMM during
// shutdown. It returns the channels whose native close is still owed; the
// caller issues those closes, on the run-loop thread while the loop lives —
// the same thread cleanupDial uses for a cancelled dial. Sending them from
// this goroutine races IOBluetooth callbacks delivered on the loop thread.
func (b *Bridge) cancelPendingDials() (sdpChannel objc.ID, dialChannels []objc.ID) {
	b.mu.Lock()
	var dials []*dialState
	if b.sdpDial != nil {
		dials = append(dials, b.sdpDial)
		b.sdpDial = nil
	}
	if b.openDial != nil {
		dials = append(dials, b.openDial)
		b.openDial = nil
	}
	sdpChannel = b.sdpChannel
	sdpOpened := b.sdpOpened
	b.sdpChannel = 0
	b.sdpOpened = false
	b.sdpData = nil
	b.sdpRecords = nil
	if sdpChannel != 0 && sdpOpened {
		// Register the close so Bridge.Close can wait for its callback, the
		// same way it waits for installed RFCOMM channels.
		id := uintptr(sdpChannel)
		if b.closing[id] == nil {
			b.closing[id] = make(chan struct{})
		}
	}
	b.mu.Unlock()
	for _, dial := range dials {
		if conn, ok := dial.abandon(); ok && conn != nil {
			_ = conn.Close()
		}
		if channel := objc.ID(dial.takeChannel()); channel != 0 {
			dialChannels = append(dialChannels, channel)
		}
		dial.finish(nil, ErrBridgeClosed)
		b.retireDial(dial)
	}
	return sdpChannel, dialChannels
}

type darwinChannel struct {
	bridge *Bridge
	id     uintptr
	mtu    int

	closeOnce sync.Once
}

func (c *darwinChannel) MTU() int { return c.mtu }

func (c *darwinChannel) WriteChunk(p []byte, done <-chan struct{}, deadline time.Time) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(p) > maxWriteChunk {
		return 0, fmt.Errorf("macbridge: RFCOMM write chunk %d exceeds %d", len(p), maxWriteChunk)
	}
	// Do not enqueue a write that is already past its deadline: the radio would
	// still perform it after the caller gave up.
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	request := newWriteRequest(p)
	id, ok := c.bridge.writes.add(request)
	if !ok {
		return 0, ErrBridgeClosed
	}
	// On completion the callback removes the entry; on timeout/done retire it so
	// a late radio write still has a live buffer while the active map stays
	// clean.
	defer c.bridge.writes.retire(id)

	if err := c.bridge.loop.Post(func() { c.bridge.startAsyncWrite(id, c.id, request) }); err != nil {
		c.bridge.writes.discard(id)
		return 0, err
	}

	waitDeadline := deadline
	bounded := false
	if waitDeadline.IsZero() {
		// A missing deadline must not stall the mux writer forever. On timeout
		// close the channel so the link fails instead of silently hanging.
		waitDeadline = time.Now().Add(rfcommWriteTimeout)
		bounded = true
	}
	err := awaitWrite(request, done, waitDeadline)
	if bounded && errors.Is(err, os.ErrDeadlineExceeded) {
		_ = c.CloseChannel()
	}
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *darwinChannel) CloseChannel() error {
	c.closeOnce.Do(func() {
		c.bridge.mu.Lock()
		address := c.bridge.channels[c.id]
		c.bridge.mu.Unlock()
		closeWait := c.bridge.beginChannelClose(c.id, address)
		if err := c.bridge.loop.Post(func() {
			// Issue the close while the retained channel/device are still held;
			// the rfcommChannelClosed callback (or the timeout fallback below)
			// runs forgetChannel, which releases them and wakes the waiter.
			c.bridge.closeIfKnown(c.id, c.bridge.api.closeChannel)
		}); err != nil {
			if closeWait != nil {
				c.bridge.clearChannelClose(c.id)
			}
			return
		}
		if closeWait == nil {
			return
		}
		timer := time.NewTimer(c.bridge.closeTimeout)
		defer timer.Stop()
		select {
		case <-closeWait:
		case <-c.bridge.loop.Done():
		case <-timer.C:
			// The callback was lost. Release the channel on the loop thread if
			// it is still alive; keeping references is safer than a possible
			// use-after-free when the loop is gone.
			_ = c.bridge.loop.Post(func() { c.bridge.forgetChannel(c.id) })
		}
	})
	return nil
}
