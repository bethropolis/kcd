package contacts

import (
	"context"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

// Handle routes response packets; all parsing and disk I/O runs in a
// worker goroutine so Handle returns immediately (rule 9). One goroutine
// per device at a time: a busy device's extra responses are dropped (the
// next sync refetches anything unfetched) instead of piling up on the
// plugin mutex, each retaining a full packet copy.
func (p *ContactsPlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	switch pkt.Type {
	case PacketTypeContactsResponseUIDs:
		body := append([]byte(nil), pkt.Body...)
		if !p.acquireSync(dev.ID()) {
			p.logger.Debug("contacts: sync already in flight, dropping uids response", log.String("device_id", dev.ID()))
			return nil
		}
		go func() {
			defer p.releaseSync(dev.ID())
			p.handleUIDsResponse(dev, body)
		}()
		return nil
	case PacketTypeContactsResponseVCards:
		body := append([]byte(nil), pkt.Body...)
		devID := dev.ID()
		if !p.acquireSync(devID) {
			p.logger.Debug("contacts: sync already in flight, dropping vcards response", log.String("device_id", devID))
			return nil
		}
		go func() {
			defer p.releaseSync(devID)
			p.handleVCardsResponse(devID, body)
		}()
		return nil
	default:
		return nil
	}
}

func (p *ContactsPlugin) acquireSync(deviceID string) bool {
	p.inFlightMu.Lock()
	defer p.inFlightMu.Unlock()
	if p.inFlight == nil {
		p.inFlight = make(map[string]bool)
	}
	if p.inFlight[deviceID] {
		return false
	}
	p.inFlight[deviceID] = true
	return true
}

func (p *ContactsPlugin) releaseSync(deviceID string) {
	p.inFlightMu.Lock()
	defer p.inFlightMu.Unlock()
	delete(p.inFlight, deviceID)
}

// RequestSync asks the phone for all contact UIDs and timestamps. The body
// must be {} not null: at least one phone build aborts the link on null.
func (p *ContactsPlugin) RequestSync(dev device.Peer) error {
	pkt, err := protocol.NewPacket(PacketTypeContactsRequestUIDs, map[string]any{})
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

// requestVCards asks for vCards of the given UIDs, chunked to bound
// outbound packet size.
func (p *ContactsPlugin) requestVCards(dev device.Peer, uids []string) error {
	for _, chunk := range chunkUIDs(uids, vcardChunkSize) {
		body := map[string]any{"uids": chunk}
		pkt, err := protocol.NewPacket(PacketTypeContactsRequestVCards, body)
		if err != nil {
			return err
		}
		if err := dev.Send(pkt); err != nil {
			return err
		}
	}
	return nil
}

func chunkUIDs(uids []string, size int) [][]string {
	var chunks [][]string
	for len(uids) > 0 {
		n := size
		if len(uids) < n {
			n = len(uids)
		}
		chunks = append(chunks, uids[:n])
		uids = uids[n:]
	}
	return chunks
}

func (p *ContactsPlugin) emit(deviceID string, payload map[string]any) {
	if p.bus == nil {
		return
	}
	p.bus.Publish(events.TypeContactsUpdated, deviceID, payload)
}
