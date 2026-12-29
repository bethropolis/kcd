package mpris

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func newTestMPRIS(t *testing.T, bus *events.Bus) *MPRISPlugin {
	t.Helper()
	// Never let a test read or write the user's real album-art cache.
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	p := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if p.watchCancel != nil {
		t.Cleanup(p.watchCancel)
	}
	return p
}

func TestHandleSynthesizesAndroidPlaybackStatus(t *testing.T) {
	p := newTestMPRIS(t, events.NewBus(log.Nop()))
	dev := testSender{id: "phone"}

	playing := MPRISRequest{Player: "Spotify", Title: "Track", IsPlaying: true}
	if err := p.Handle(context.Background(), dev, newMPRISPacket(t, playing)); err != nil {
		t.Fatal(err)
	}
	if got := p.RemoteState(dev.ID()); got == nil || got.PlaybackStatus != "Playing" {
		t.Fatalf("playing status = %+v", got)
	}

	paused := MPRISRequest{Player: "Spotify", Title: "Track", IsPlaying: false}
	if err := p.Handle(context.Background(), dev, newMPRISPacket(t, paused)); err != nil {
		t.Fatal(err)
	}
	if got := p.RemoteState(dev.ID()); got == nil || got.PlaybackStatus != "Paused" {
		t.Fatalf("paused status = %+v", got)
	}
}

func TestRequestPlayerListUntilReadyRetries(t *testing.T) {
	old := playerListRetryBackoff
	playerListRetryBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { playerListRetryBackoff = old })

	p := newTestMPRIS(t, events.NewBus(log.Nop()))
	sender := &countingSender{testSender: testSender{id: "phone"}}
	p.requestPlayerListUntilReady(context.Background(), sender)
	if got := sender.sends.Load(); got != 3 {
		t.Fatalf("sent %d requests, want 3", got)
	}

	p.mu.Lock()
	p.remoteLists[sender.ID()] = true
	p.mu.Unlock()
	p.requestPlayerListUntilReady(context.Background(), sender)
	if got := sender.sends.Load(); got != 3 {
		t.Fatalf("sent %d requests after player list arrived, want 3", got)
	}
}

type replySender struct {
	testSender
	bus  *events.Bus
	once sync.Once
}

func (s *replySender) Send(*protocol.Packet) error {
	s.once.Do(func() {
		s.bus.Publish(events.TypeMprisUpdate, s.ID(), &NowPlaying{Player: "Spotify"})
	})
	return nil
}

func TestOnConnectRegistersDeviceAndRetainsState(t *testing.T) {
	p := newTestMPRIS(t, events.NewBus(log.Nop()))
	dev := testSender{id: "phone"}

	p.mu.Lock()
	p.remoteLists[dev.ID()] = true
	p.remoteStates[dev.ID()] = &NowPlaying{Title: "last track"}
	p.mu.Unlock()

	p.OnConnect(dev)

	p.mu.Lock()
	_, registered := p.devices[dev.ID()]
	_, hasList := p.remoteLists[dev.ID()]
	state := p.remoteStates[dev.ID()]
	p.mu.Unlock()
	if !registered {
		t.Fatal("OnConnect did not register the device for local broadcasts")
	}
	if hasList {
		t.Fatal("OnConnect kept the old player-list discovery gate")
	}
	if state == nil || state.Title != "last track" {
		t.Fatal("OnConnect dropped the retained remote state")
	}
}

func TestEmptyPlayerListAnswerStopsDiscoveryRetries(t *testing.T) {
	p := newTestMPRIS(t, events.NewBus(log.Nop()))
	dev := testSender{id: "phone"}

	// Raw body: MPRISRequest's omitempty tag would drop an empty list.
	answer := newMPRISRawPacket(t, map[string]interface{}{"playerList": []string{}})
	if err := p.Handle(context.Background(), dev, answer); err != nil {
		t.Fatal(err)
	}
	if !p.hasRemoteData(dev.ID()) {
		t.Fatal("answered empty player list did not complete discovery")
	}

	sender := &countingSender{testSender: testSender{id: "phone"}}
	p.mu.Lock()
	p.devices[sender.ID()] = sender
	p.mu.Unlock()
	// The answered device above is a different sender instance; drive the
	// retry loop for the same ID with a counting sender.
	p.requestPlayerListUntilReady(context.Background(), sender)
	if got := sender.sends.Load(); got != 0 {
		t.Fatalf("sent %d requests after empty list answered, want 0", got)
	}
}

func TestPlayerListPruneClearsStaleTimer(t *testing.T) {
	old := remoteStateStaleGrace
	remoteStateStaleGrace = 25 * time.Millisecond
	t.Cleanup(func() { remoteStateStaleGrace = old })

	bus := events.NewBus(log.Nop())
	p := newTestMPRIS(t, bus)
	dev := testSender{id: "phone"}
	p.mu.Lock()
	p.remoteStates[dev.ID()] = &NowPlaying{Player: "Spotify", Title: "last track"}
	p.startStaleTimerLocked(dev.ID())
	p.mu.Unlock()

	sub := bus.Subscribe(8, events.TypeMprisUpdate)
	defer sub.Close()

	answer := MPRISRequest{PlayerList: []string{"OtherPlayer"}}
	if err := p.Handle(context.Background(), dev, newMPRISPacket(t, answer)); err != nil {
		t.Fatal(err)
	}
	pruned := waitMprisEvent(t, sub.C)
	if pruned.Title != "" || pruned.Stale {
		t.Fatalf("prune event = %+v, want empty non-stale update", pruned)
	}

	p.mu.RLock()
	_, timerLeft := p.staleTimers[dev.ID()]
	p.mu.RUnlock()
	if timerLeft {
		t.Fatal("prune left the stale timer armed")
	}

	select {
	case ev := <-sub.C:
		t.Fatalf("unexpected second event after prune: %+v", ev.Payload)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestOnDisconnectMarksStaleThenExpires(t *testing.T) {
	old := remoteStateStaleGrace
	remoteStateStaleGrace = 25 * time.Millisecond
	t.Cleanup(func() { remoteStateStaleGrace = old })

	bus := events.NewBus(log.Nop())
	p := newTestMPRIS(t, bus)
	dev := testSender{id: "phone"}
	p.mu.Lock()
	p.remoteStates[dev.ID()] = &NowPlaying{
		Player: "Spotify", Title: "last track", PlaybackStatus: "Playing",
		AlbumArtUrl: "kdeconnect:/artUri?kdeArtHash=760817800",
	}
	p.mu.Unlock()

	sub := bus.Subscribe(8, events.TypeMprisUpdate)
	defer sub.Close()

	p.OnDisconnect(dev)
	stale := waitMprisEvent(t, sub.C)
	if !stale.Stale || stale.Title != "last track" {
		t.Fatalf("disconnect state = %+v, want retained stale track", stale)
	}
	if stale.AlbumArtUrl != "" || !stale.ArtPending {
		t.Errorf("stale art = %q pending=%v, want empty pending URL", stale.AlbumArtUrl, stale.ArtPending)
	}
	expired := waitMprisEvent(t, sub.C)
	if !expired.Stale || expired.Title != "" {
		t.Fatalf("expiry state = %+v, want empty stale state", expired)
	}
	p.mu.RLock()
	_, retained := p.remoteStates[dev.ID()]
	p.mu.RUnlock()
	if retained {
		t.Fatal("expired remote state was retained")
	}
}

func waitMprisEvent(t *testing.T, ch <-chan events.Event) *NowPlaying {
	t.Helper()
	select {
	case event := <-ch:
		state, ok := event.Payload.(*NowPlaying)
		if !ok {
			t.Fatalf("event payload = %T, want *NowPlaying", event.Payload)
		}
		return state
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for MPRIS event")
		return nil
	}
}

func TestRefreshRemoteStatesWaitsForReply(t *testing.T) {
	bus := events.NewBus(log.Nop())
	p := newTestMPRIS(t, bus)
	dev := &replySender{testSender: testSender{id: "phone"}, bus: bus}
	p.mu.Lock()
	p.devices[dev.ID()] = dev
	p.mu.Unlock()

	start := time.Now()
	p.RefreshRemoteStates(context.Background(), []device.Peer{dev}, 500*time.Millisecond)
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("refresh waited %s despite an immediate reply", elapsed)
	}
}

func TestNewMPRISPluginNilBusDoesNotPanic(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	p := NewMPRISPlugin(nil, nil, false, config.MPRISConfig{}, log.Nop())
	if p.watchCancel != nil {
		t.Cleanup(p.watchCancel)
	}
	if p.bus != nil {
		t.Fatal("bus should stay nil")
	}
	// syncRemotePoller is also reachable from subscriber-change paths;
	// with no bus it must be a no-op, not a dereference.
	p.syncRemotePoller()
}
