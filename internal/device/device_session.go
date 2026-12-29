package device

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// reconnectCooldown refuses new handshakes this long after one completes,
// so post-roam bursts can't churn duplicate resolution. 1s matches Android.
const reconnectCooldown = 1 * time.Second

// Connect establishes the device connection, replacing any existing one:
// the old socket closes, its readLoop exits, and disconnectConn ignores it.
func (d *Device) Connect(ctx context.Context, conn *transport.Conn, dispatch func(context.Context, *Device, *protocol.Packet) bool, onConnect func(*Device), onDisconnect func(*Device, uint64)) {
	kind := conn.Kind()
	bluetoothAddress := conn.BluetoothAddress()
	var tcpIP net.IP
	if tcpAddr, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
		tcpIP = tcpAddr.IP
	}

	d.sendMu.Lock()
	d.mu.Lock()
	d.pluginDispatch = dispatch
	d.onConnect = onConnect
	d.onDisconnect = onDisconnect

	var oldConn *transport.Conn
	var oldSendChan chan *protocol.Packet
	var oldAddr, newAddr string
	if d.conn != nil {
		oldConn = d.conn
		oldSendChan = d.sendChan
		oldDone := d.done
		oldAddr = oldConn.RemoteAddr().String()
		newAddr = conn.RemoteAddr().String()
		d.closeOnce.Do(func() {
			if oldDone != nil {
				close(oldDone)
			}
		})
	}

	if d.conn == nil {
		d.connectedSince = time.Now()
	}
	d.conn = conn
	d.sessionGen++

	// Renew the send channel on (re)connect in case it was closed during disconnect.
	d.sendChan = make(chan *protocol.Packet, 32)
	d.done = make(chan struct{})
	d.closeOnce = sync.Once{}

	// Cache the transport before callbacks: plugins use TransportKind during
	// OnConnect and must see the session that is actually active.
	d.transportKind = kind
	if kind == transport.KindBluetooth && bluetoothAddress != "" {
		d.bluetoothAddress = bluetoothAddress
	}
	// A LAN session no longer erases the Bluetooth address: both are dial
	// targets, symmetric with lastIP, and transportKind records which one is
	// active. Wiping it made Bluetooth unrecoverable after a single LAN
	// reconnect.
	if tcpIP != nil {
		d.lastIP = tcpIP
	}
	// connectStarted distinguishes quick drops from stable connections,
	// and doubles as the duplicate-cooldown clock (see InCooldown).
	d.connectStarted = time.Now()
	d.lastConnect = d.connectStarted
	bus := d.bus
	// Capture this session's channel/done/conn for the writer: re-reading
	// d.sendChan in writerLoop lets a superseded writer drain the NEW
	// session's channel when scheduled late, breaking sole-writer.
	// The onConnect parameter needs no capture: it is this call's own
	// copy. Reading d.onConnect after unlock would race a concurrent
	// Connect and could run its callback here.
	sendChan := d.sendChan
	done := d.done
	gen := d.sessionGen
	d.mu.Unlock()
	d.sendMu.Unlock()

	// Release the predecessor session before deciding whether this connect
	// was itself superseded: even a superseded call owns the connection
	// and queue it replaced, and skipping cleanup here would leak them.
	if oldConn != nil {
		_ = oldConn.Close()
		releaseQueuedPackets(oldSendChan)
		d.logger.Debug("replacing superseded connection",
			log.String("old_addr", oldAddr),
			log.String("new_addr", newAddr))
	}

	// A concurrent Connect may have superseded this session while it was
	// installing. The winner already published and ran its lifecycle;
	// running them again here would duplicate both for one live session.
	d.mu.Lock()
	superseded := d.sessionGen != gen || d.conn != conn
	d.mu.Unlock()
	if superseded {
		d.logger.Debug("device connect superseded before lifecycle",
			log.String("old_addr", oldAddr), log.String("new_addr", newAddr))
		return
	}

	d.logger.Info("device connected", log.String("remote_addr", conn.RemoteAddr().String()))
	if bus != nil {
		bus.Publish(events.TypeDeviceConnected, d.id, map[string]interface{}{
			"name":           d.Name(),
			"type":           d.Type(),
			"connectedSince": d.ConnectedSince().UnixNano(),
		})
	}

	// The writer must be running before OnConnect: handlers may enqueue their
	// first packet there, and a blocked callback must not stall the socket.
	go d.writerLoop(ctx, conn, sendChan, done)

	d.runLifecycle(onConnect)

	go d.readLoop(ctx, conn)
}

// runLifecycle invokes a plugin lifecycle callback with panic recovery. Connect
// still runs OnConnect before reads begin so plugins see setup before packets;
// Disconnect runs it in a goroutine so slow cleanup cannot delay reconnect.
func (d *Device) runLifecycle(cb func(*Device)) {
	if cb == nil {
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			d.logger.Error("plugin lifecycle callback panic", log.Any("error", recovered))
		}
	}()
	cb(d)
}

// releaseQueuedPackets drops packets left on a superseded session's queue.
// The old writer may already have exited, so nobody else will release them.
func releaseQueuedPackets(ch chan *protocol.Packet) {
	if ch == nil {
		return
	}
	for {
		select {
		case pkt := <-ch:
			protocol.ReleasePacket(pkt)
		default:
			return
		}
	}
}

// teardownLocked closes the installed session. Caller holds sendMu and mu
// and has verified a session is installed. The send queue is captured for
// draining after unlock: queued packets are pooled and must be released,
// not leaked to the GC on every disconnect.
func (d *Device) teardownLocked() (onDisc func(*Device, uint64), gen uint64, bus *events.Bus, sendChan chan *protocol.Packet) {
	d.lastSeen = time.Now()
	d.logger.Info("device disconnected")
	_ = d.conn.Close()
	d.conn = nil
	d.connectedSince = time.Time{}
	d.lastConnect = time.Time{}
	onDisc = d.onDisconnect
	gen = d.sessionGen
	bus = d.bus
	sendChan = d.sendChan
	d.closeOnce.Do(func() {
		if d.done != nil {
			close(d.done)
		}
	})
	return onDisc, gen, bus, sendChan
}

func (d *Device) finishTeardown(onDisc func(*Device, uint64), gen uint64, bus *events.Bus, sendChan chan *protocol.Packet) {
	releaseQueuedPackets(sendChan)
	// Publish state before plugin cleanup: reconnect and watchers must not
	// wait for a slow OnDisconnect handler.
	if bus != nil {
		bus.Publish(events.TypeDeviceDisconnected, d.id, nil)
	}
	if onDisc != nil {
		go d.runLifecycle(func(dev *Device) { onDisc(dev, gen) })
	}
}

// Disconnect terminates the session and stops the loops.
func (d *Device) Disconnect() {
	d.sendMu.Lock()
	d.mu.Lock()
	d.lastSeen = time.Now()

	if d.conn == nil {
		d.mu.Unlock()
		d.sendMu.Unlock()
		return
	}

	onDisc, gen, bus, sendChan := d.teardownLocked()
	d.mu.Unlock()
	d.sendMu.Unlock()
	d.finishTeardown(onDisc, gen, bus, sendChan)
}

// IsConnected returns whether the device currently has an active connection.
func (d *Device) IsConnected() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.conn != nil
}

// disconnectConn handles a session's death, ignoring conns superseded by a
// newer authenticated one; only the current session triggers disconnect.
func (d *Device) disconnectConn(conn *transport.Conn) {
	d.sendMu.Lock()
	d.mu.Lock()

	if d.conn != conn {
		d.mu.Unlock()
		d.sendMu.Unlock()
		d.logger.Debug("ignoring disconnect from superseded connection")
		return
	}

	onDisc, gen, bus, sendChan := d.teardownLocked()
	d.mu.Unlock()
	d.sendMu.Unlock()
	d.finishTeardown(onDisc, gen, bus, sendChan)
}
