//go:build darwin

package macbridge

import (
	"context"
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

	closed         atomic.Bool
	dataBeforeGate atomic.Int64
	closeOnce      sync.Once
	writes         *writeRegistry
	conns          map[uintptr]*RFCOMMConn
	channels       map[uintptr]string
	devices        map[uintptr]uintptr
	early          *earlyData
	sdpDial        *dialState
	sdpDevice      objc.ID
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
		logger:    logger,
		api:       api,
		loop:      loop,
		delegate:  delegate,
		deliver:   deliver,
		callbacks: newCallbackTable(),
		claims:    NewAddressClaims(),
		dialGate:  newDialGate(),
		writes:    newWriteRegistry(),
		conns:     make(map[uintptr]*RFCOMMConn),
		channels:  make(map[uintptr]string),
		devices:   make(map[uintptr]uintptr),
		early:     newEarlyData(64 << 10),
	}
	if err := loop.PostWait(context.Background(), func() { logDelegateDiagnostics(&api.cache, delegate, api) }); err != nil {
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

	b.logger.Debug("macbridge: dial start", log.String("address", canonical))
	dial := newDialState(ctx, canonical)
	if err := b.loop.PostBeforeRun(func() { b.startDial(dial) }); err != nil {
		return nil, err
	}
	conn, err := awaitDial(ctx, b.loop.Done(), dial, func() { b.cancelDial(dial) })
	if err != nil {
		b.logger.Debug("macbridge: dial failed",
			log.String("address", canonical), log.Error(err))
		return nil, fmt.Errorf("macbridge: dial %s: %w", canonical, err)
	}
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
	if !b.api.devicePaired(device) {
		b.logger.Debug("macbridge: dial device is not OS-paired",
			log.String("address", dial.canonical))
		b.finishDial(dial, nil, fmt.Errorf("%w: %s", ErrNotPaired, dial.canonical))
		return
	}
	if err := b.dialStopped(dial); err != nil {
		b.finishDial(dial, nil, err)
		return
	}

	// Android assigns the RFCOMM channel dynamically, and KDE Connect can
	// advertise a different channel after an app restart. Always refresh SDP;
	// macOS's cached records can point at a stale channel.
	uuids, err := b.api.serviceUUIDs()
	if err != nil {
		b.finishDial(dial, nil, err)
		return
	}
	if err := b.dialStopped(dial); err != nil {
		b.finishDial(dial, nil, err)
		return
	}
	b.beginSDP(dial, device)
	b.logger.Debug("macbridge: dial SDP query start", log.String("address", dial.canonical))
	if err := b.api.startSDPQuery(device, b.delegate, uuids); err != nil {
		b.clearSDPDial(dial)
		b.logger.Debug("macbridge: dial SDP query failed",
			log.String("address", dial.canonical), log.Error(err))
		b.finishDial(dial, nil, err)
		return
	}
}

// beginSDP installs the one in-flight SDP owner and fails a previous dial that
// was still waiting on it. The OS callback identifies only the device, not the
// query, so clearing the old owner before starting a new query keeps a late
// completion from being applied to a newer dial.
func (b *Bridge) beginSDP(dial *dialState, device objc.ID) {
	b.mu.Lock()
	old := b.sdpDial
	b.sdpDial = dial
	b.sdpDevice = device
	b.mu.Unlock()
	if old != nil && old != dial {
		b.finishDial(old, nil, fmt.Errorf("macbridge: SDP query superseded"))
	}
}

func (b *Bridge) clearSDPDial(dial *dialState) {
	b.mu.Lock()
	if b.sdpDial == dial {
		b.sdpDial = nil
		b.sdpDevice = 0
	}
	b.mu.Unlock()
}

func (b *Bridge) resolveService(device objc.ID) (uint8, error) {
	uuids, err := b.api.serviceUUIDs()
	if err != nil {
		return 0, err
	}
	for _, uuid := range uuids {
		record := b.api.serviceRecord(device, uuid)
		if record == 0 {
			continue
		}
		channel, err := b.api.rfcommChannelID(record)
		if err != nil {
			continue
		}
		return channel, nil
	}
	return 0, fmt.Errorf("%w: enable Bluetooth in KDE Connect on the phone", ErrNoService)
}

func (b *Bridge) dialDeviceID(dial *dialState) objc.ID {
	dial.mu.Lock()
	defer dial.mu.Unlock()
	return objc.ID(dial.device)
}

func (b *Bridge) handleSDPComplete(device objc.ID, status int32) {
	b.mu.Lock()
	dial := b.sdpDial
	expected := b.sdpDevice
	if dial != nil && expected != 0 && device != 0 && expected != device {
		// A completion for a superseded device must not touch the current
		// query; leave its owner in place.
		b.mu.Unlock()
		b.logger.Debug("macbridge: SDP completion ignored: device mismatch", log.Int("status", int(status)))
		return
	}
	b.sdpDial = nil
	b.sdpDevice = 0
	b.mu.Unlock()
	if dial == nil {
		b.logger.Debug("macbridge: SDP completion ignored: no active dial", log.Int("status", int(status)))
		return
	}
	b.logger.Debug("macbridge: dial SDP complete",
		log.String("address", dial.canonical), log.Int("status", int(status)))
	if err := b.dialStopped(dial); err != nil {
		b.finishDial(dial, nil, err)
		return
	}
	if status != 0 {
		b.finishDial(dial, nil, fmt.Errorf("macbridge: SDP query status %d", status))
		return
	}
	if device == 0 {
		device = b.dialDeviceID(dial)
	}
	channel, err := b.resolveService(device)
	if err != nil {
		b.logger.Debug("macbridge: dial SDP has no KDE Connect service",
			log.String("address", dial.canonical), log.Error(err))
		b.finishDial(dial, nil, err)
		return
	}
	b.logger.Debug("macbridge: dial SDP resolved service",
		log.String("address", dial.canonical), log.Int("channel", int(channel)))
	b.openChannel(dial, device, channel)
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
	b.mu.Unlock()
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
	b.closeDialChannel(dial)
	b.releaseDialDevice(dial)
}

func (b *Bridge) closeDialChannel(dial *dialState) {
	b.clearSDPDial(dial)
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
		b.cancelPendingDials()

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

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		select {
		case <-b.loop.Done():
		default:
			_ = b.loop.PostWait(ctx, func() {
				for _, id := range channels {
					b.api.closeChannel(objc.ID(id))
					b.forgetChannel(id)
				}
				if notification != 0 {
					b.api.cache.sendVoid(objc.ID(notification), "unregister")
				}
				if record != 0 && handle != 0 && b.api.removeService != nil {
					b.api.removeService(handle)
				}
			})
		}
		cancel()

		if err := b.loop.Close(); err != nil {
			b.logger.Warn("macbridge: run loop shutdown", log.Error(err))
		} else {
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
// shutdown and closes the channel it may already have opened.
func (b *Bridge) cancelPendingDials() {
	b.mu.Lock()
	var dials []*dialState
	if b.sdpDial != nil {
		dials = append(dials, b.sdpDial)
		b.sdpDial = nil
		b.sdpDevice = 0
	}
	if b.openDial != nil {
		dials = append(dials, b.openDial)
		b.openDial = nil
	}
	b.mu.Unlock()
	for _, dial := range dials {
		if conn, ok := dial.abandon(); ok && conn != nil {
			_ = conn.Close()
		}
		if channel := objc.ID(dial.takeChannel()); channel != 0 {
			b.api.closeChannel(channel)
		}
		dial.finish(nil, ErrBridgeClosed)
		b.retireDial(dial)
	}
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
		_ = c.bridge.loop.Post(func() {
			c.bridge.forgetChannel(c.id)
			c.bridge.api.closeChannel(objc.ID(c.id))
		})
	})
	return nil
}
