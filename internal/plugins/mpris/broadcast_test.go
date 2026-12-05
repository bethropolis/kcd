package mpris

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/testutil"
	"github.com/godbus/dbus/v5"
)

type releasingPeer struct {
	*testutil.FakeSender
	mu     sync.Mutex
	bodies [][]byte
}

func (p *releasingPeer) Send(pkt *protocol.Packet) error {
	p.mu.Lock()
	p.bodies = append(p.bodies, append([]byte(nil), pkt.Body...))
	p.mu.Unlock()
	protocol.ReleasePacket(pkt)
	return nil
}

func (p *releasingPeer) lastBody(t *testing.T) []byte {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.bodies) == 0 {
		t.Fatal("peer received no packet")
	}
	return p.bodies[len(p.bodies)-1]
}

func TestBroadcastsGiveEachPeerItsOwnPacket(t *testing.T) {
	a := &releasingPeer{FakeSender: testutil.NewFakeSender("a")}
	b := &releasingPeer{FakeSender: testutil.NewFakeSender("b")}
	p := &MPRISPlugin{
		devices: map[string]device.Peer{"a": a, "b": b},
		logger:  log.Nop(),
	}

	p.broadcast(&NowPlaying{Player: "Phone", Title: "Song"})
	for name, peer := range map[string]*releasingPeer{"a": a, "b": b} {
		var got map[string]any
		if err := json.Unmarshal(peer.lastBody(t), &got); err != nil {
			t.Fatalf("%s broadcast body: %v", name, err)
		}
		if got["title"] != "Song" {
			t.Fatalf("%s broadcast body = %v", name, got)
		}
	}

	p.sendPlayerListBroadcast()
	for name, peer := range map[string]*releasingPeer{"a": a, "b": b} {
		var got map[string]any
		if err := json.Unmarshal(peer.lastBody(t), &got); err != nil {
			t.Fatalf("%s player list body: %v", name, err)
		}
		if _, ok := got["playerList"]; !ok {
			t.Fatalf("%s player list body = %v", name, got)
		}
	}

	p.players = map[string]*trackedPlayer{
		"Phone": {displayName: "Phone", uniqueName: ":1.2"},
	}
	p.handleSeeked(&dbus.Signal{Sender: ":1.2", Body: []any{int64(5_000_000)}}, map[string]string{":1.2": "Phone"})
	for name, peer := range map[string]*releasingPeer{"a": a, "b": b} {
		body := peer.lastBody(t)
		if !json.Valid(body) || !strings.Contains(string(body), `"pos"`) {
			t.Fatalf("%s seek body = %q", name, body)
		}
	}
}
