package mpris

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/testutil"
)

func TestNilDBusKeepsPhoneStateAndHandlesLocalRequests(t *testing.T) {
	p := &MPRISPlugin{
		logger:           log.Nop(),
		devices:          make(map[string]device.Peer),
		remoteStates:     make(map[string]*NowPlaying),
		remoteStateTimes: make(map[string]time.Time),
		positionTrackers: make(map[string]*remotePositionTracker),
		players:          make(map[string]*trackedPlayer),
		reconcileCh:      make(chan struct{}, 1),
	}
	dev := testutil.NewFakeSender("phone")
	data, err := json.Marshal(MPRISRequest{Player: "Phone Music", Title: "Track", IsPlaying: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(context.Background(), dev, &protocol.Packet{Type: "kdeconnect.mpris", Body: data}); err != nil {
		t.Fatalf("Handle remote state: %v", err)
	}
	if p.remoteStates[dev.ID()].Title != "Track" {
		t.Fatal("phone player state was not retained without D-Bus")
	}
	request, err := protocol.NewPacket("kdeconnect.mpris.request", MPRISRequest{Player: "missing", RequestNowPlaying: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(context.Background(), dev, request); err != nil {
		t.Fatalf("Handle local player request without D-Bus: %v", err)
	}
}
