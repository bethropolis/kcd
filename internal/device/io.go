package device

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// writeTimeout bounds one WritePacket call: anything slower is a half-open
// zombie keepalive cannot save, so time out into the disconnect path.
const writeTimeout = 10 * time.Second

// ErrNotConnected reports a Send attempted with no live session.
var ErrNotConnected = errors.New("device: not connected")

// ErrDropped reports a Send that was discarded (queue full, or packet type
// not allowed in the current pairing state). Ownership of the packet is
// released either way; callers must not also release it.
var ErrDropped = errors.New("device: packet dropped")

func (d *Device) Send(p *protocol.Packet) error {
	// Serialize against session replacement: otherwise Send can observe an
	// open done and enqueue into a channel whose writer is already exiting.
	d.sendMu.Lock()
	defer d.sendMu.Unlock()

	d.mu.RLock()
	connected := d.conn != nil
	sendChan := d.sendChan
	done := d.done
	state := d.state
	d.mu.RUnlock()

	if !connected {
		protocol.ReleasePacket(p)
		return ErrNotConnected
	}
	if !packetAllowed(state, p.Type) {
		d.logger.Debug("dropping packet for unpaired device", log.String("type", p.Type))
		protocol.ReleasePacket(p)
		return fmt.Errorf("%w: type %s not allowed while %s", ErrDropped, p.Type, state)
	}

	select {
	case <-done:
		protocol.ReleasePacket(p)
		return ErrNotConnected
	case sendChan <- p:
		return nil
	default:
		d.logger.Warn("send channel full, dropping packet", log.String("type", p.Type))
		protocol.ReleasePacket(p)
		return ErrDropped
	}
}

func (d *Device) readLoop(ctx context.Context, conn *transport.Conn) {
	d.mu.RLock()
	dispatch := d.pluginDispatch
	d.mu.RUnlock()

	if conn == nil {
		return
	}

	defer d.disconnectConn(conn)

	for {
		if ctx.Err() != nil {
			return
		}

		pkt, err := conn.ReadPacket()
		if err != nil {
			if errors.Is(err, protocol.ErrPacketTooLarge) {
				d.logger.Warn("dropping oversized packet, keeping connection", log.Error(err))
				continue
			}
			if errors.Is(err, protocol.ErrMalformedPacket) {
				d.logger.Warn("dropping malformed packet, keeping connection", log.Error(err))
				continue
			}
			d.logger.Debug("read packet error (disconnecting)", log.Error(err))
			return
		}

		if dispatch != nil {
			if d.State() != StatePaired && pkt.Type != protocol.TypeIdentity && pkt.Type != protocol.TypePair {
				d.logger.Debug("dropping packet from unpaired device", log.String("type", pkt.Type))
				protocol.ReleasePacket(pkt)
			} else if dispatch(ctx, d, pkt) {
				// No worker accepted the packet, so the read loop owns it.
				protocol.ReleasePacket(pkt)
			}
			// A queued packet is released by its plugin worker; releasing here
			// would hand the same packet to two consumers.
		} else {
			protocol.ReleasePacket(pkt)
		}
	}
}

// writerLoop is the sole socket writer for one session generation: it
// drains only the channel/done/conn captured at Connect, so a superseded
// writer exits on its own done instead of competing with its replacement.
// Any write failure ends the session: a stream that cannot carry one
// packet will not carry the next either.
func (d *Device) writerLoop(ctx context.Context, conn *transport.Conn, sendChan chan *protocol.Packet, done chan struct{}) {

	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case pkt := <-sendChan:
			if !packetAllowed(d.State(), pkt.Type) {
				d.logger.Debug("dropping queued packet for unpaired device", log.String("type", pkt.Type))
				protocol.ReleasePacket(pkt)
				continue
			}
			if conn == nil {
				protocol.ReleasePacket(pkt)
				continue
			}
			d.logger.Debug("sending packet", log.String("type", pkt.Type))
			_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			err := conn.WritePacket(pkt)
			_ = conn.SetWriteDeadline(time.Time{})
			if err != nil {
				d.logger.Debug("write packet error", log.Error(err))
				var netErr net.Error
				if errors.As(err, &netErr) && netErr.Timeout() {
					// Stuck socket: fail the session now instead of
					// blocking the writer forever behind Send-Q.
					d.logger.Info("write timed out, dropping zombie connection")
				}
				protocol.ReleasePacket(pkt)
				d.disconnectConn(conn)
				continue
			}
			protocol.ReleasePacket(pkt)
		}
	}
}

func packetAllowed(state PairingState, packetType string) bool {
	return state == StatePaired || packetType == protocol.TypePair
}
