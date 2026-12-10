package mpris

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/testutil"
)

type testSender struct {
	id string
}

func (s testSender) ID() string                  { return s.id }
func (s testSender) Name() string                { return "" }
func (s testSender) State() device.PairingState  { return device.StateUnpaired }
func (s testSender) Send(*protocol.Packet) error { return nil }
func (s testSender) IsConnected() bool           { return true }
func (s testSender) RemoteIP() net.IP            { return nil }
func (s testSender) PeerCert() *x509.Certificate { return nil }
func (s testSender) HasCapability(string) bool   { return false }

func TestHandleDeduplicatesRemoteMPRISUpdates(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(4, events.TypeMprisUpdate)
	defer sub.Close()

	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}
	dev := testSender{id: "device-1"}
	state := MPRISRequest{
		Player:         "Metrolist",
		Title:          "Sour Grapes",
		Artist:         "LE SSERAFIM",
		Album:          "FEARLESS",
		Pos:            1000,
		IsPlaying:      true,
		Volume:         80,
		PlaybackStatus: "Playing",
	}
	pkt := newMPRISPacket(t, state)

	if err := plugin.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub)

	positionOnly := state
	positionOnly.Pos = 2000
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, positionOnly)); err != nil {
		t.Fatal(err)
	}
	expectNoEvent(t, sub)

	got := plugin.RemoteState(dev.ID())
	if got == nil {
		t.Fatal("expected remote state")
	} else if got.Pos < positionOnly.Pos {
		t.Fatalf("expected position tracker to update to at least %d, got %d", positionOnly.Pos, got.Pos)
	}

	// A seek changes position well beyond normal phone extrapolation drift.
	// Watch clients need that position-only update to redraw the timeline.
	seeked := positionOnly
	seeked.Pos = 45_000
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, seeked)); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub)

	changed := seeked
	changed.Title = "Blue Flame"
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, changed)); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub)
}

func TestHandlePauseUpdateKeepsTrackMetadata(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(4, events.TypeMprisUpdate)
	defer sub.Close()

	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}
	dev := testSender{id: "device-pause"}
	playing := MPRISRequest{
		Player:         "Metrolist",
		Title:          "Sour Grapes",
		Artist:         "LE SSERAFIM",
		Album:          "FEARLESS",
		Length:         180_000,
		Pos:            5_000,
		IsPlaying:      true,
		CanControl:     true,
		CanPlay:        true,
		CanPause:       true,
		CanSeek:        true,
		PlaybackStatus: "Playing",
	}
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, playing)); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub)

	// A pause update can omit the track metadata. It must keep the cached
	// session visible instead of replacing it with an empty one.
	// Protocol-shaped pause: no playbackStatus and no metadata.
	paused := MPRISRequest{
		Player:    "Metrolist",
		Pos:       8_000,
		IsPlaying: false,
	}
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, paused)); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-sub.C:
		np, ok := ev.Payload.(*NowPlaying)
		if !ok {
			t.Fatalf("expected *NowPlaying payload, got %T", ev.Payload)
		}
		if np.Title != playing.Title || np.Artist != playing.Artist || np.Album != playing.Album || np.Length != playing.Length {
			t.Fatalf("pause update lost metadata: %#v", np)
		}
		if np.IsPlaying || np.PlaybackStatus != "Paused" || np.Pos != paused.Pos {
			t.Fatalf("pause state not applied: %#v", np)
		}
		if !np.CanControl || !np.CanPlay || !np.CanPause || !np.CanSeek {
			t.Fatalf("sparse pause update lost resume capabilities: %#v", np)
		}
	case <-time.After(time.Second):
		t.Fatal("expected mpris update for paused state")
	}

	if got := plugin.RemoteState(dev.ID()); got == nil || got.Title != playing.Title {
		t.Fatalf("paused remote state lost the track: %#v", got)
	}
}

func TestHandleDropsPeerFileAlbumArtURL(t *testing.T) {
	cases := []struct {
		name   string
		artURL string
	}{
		{name: "file scheme", artURL: "file:///home/user/Downloads/kcd/evil.jpg"},
		{name: "http scheme", artURL: "http://example.com/evil.jpg"},
		{name: "data scheme", artURL: "data:image/png;base64,AAAA"},
		{name: "relative path", artURL: "/tmp/evil.jpg"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bus := events.NewBus(log.Nop())
			sub := bus.Subscribe(4, events.TypeMprisUpdate)
			defer sub.Close()

			plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
			if plugin.watchCancel != nil {
				defer plugin.watchCancel()
			}
			dev := testSender{id: "device-" + tc.name}
			state := MPRISRequest{
				Player:      "Metrolist",
				Title:       "Some Track",
				AlbumArtUrl: tc.artURL,
			}

			if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, state)); err != nil {
				t.Fatal(err)
			}

			select {
			case ev := <-sub.C:
				np, ok := ev.Payload.(*NowPlaying)
				if !ok {
					t.Fatalf("expected *NowPlaying payload, got %T", ev.Payload)
				}
				if np.AlbumArtUrl != "" {
					t.Fatalf("peer %s art leaked: %q", tc.name, np.AlbumArtUrl)
				}
			case <-time.After(time.Second):
				t.Fatal("expected mpris update event")
			}

			if got := plugin.RemoteState(dev.ID()); got == nil || got.AlbumArtUrl != "" {
				t.Fatalf("remote state leaked peer art: %#v", got)
			}
		})
	}
}

func newMPRISPacket(t *testing.T, body MPRISRequest) *protocol.Packet {
	t.Helper()
	pkt, err := protocol.NewPacket("kdeconnect.mpris", body)
	if err != nil {
		t.Fatal(err)
	}
	return pkt
}

func expectEvent(t *testing.T, sub *events.Subscriber) {
	t.Helper()
	testutil.ExpectEvent(t, sub, events.TypeMprisUpdate, time.Second)
}

func expectNoEvent(t *testing.T, sub *events.Subscriber) {
	t.Helper()
	select {
	case ev := <-sub.C:
		t.Fatalf("unexpected event: %#v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

type recordingSender struct {
	id      string
	mu      sync.Mutex
	packets []*protocol.Packet
}

func (s *recordingSender) ID() string                 { return s.id }
func (s *recordingSender) Name() string               { return "" }
func (s *recordingSender) State() device.PairingState { return device.StateUnpaired }
func (s *recordingSender) Send(p *protocol.Packet) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packets = append(s.packets, p)
	return nil
}
func (s *recordingSender) IsConnected() bool           { return true }
func (s *recordingSender) RemoteIP() net.IP            { return nil }
func (s *recordingSender) PeerCert() *x509.Certificate { return nil }
func (s *recordingSender) HasCapability(string) bool   { return false }

func (s *recordingSender) sent() []*protocol.Packet {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*protocol.Packet, len(s.packets))
	copy(out, s.packets)
	return out
}

func TestHandleRequestsAlbumArtForKdeconnectURI(t *testing.T) {
	plugin := NewMPRISPlugin(nil, events.NewBus(log.Nop()), false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}
	dev := &recordingSender{id: "device-art"}

	state := MPRISRequest{
		Player:      "Spotify",
		Title:       "Some Track",
		Artist:      "Some Artist",
		IsPlaying:   true,
		AlbumArtUrl: "kdeconnect:/artUri?title=Some+Track&kdeArtHash=12345",
	}
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, state)); err != nil {
		t.Fatal(err)
	}

	// requestAlbumArt runs async — wait for the packet to be sent.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && len(dev.sent()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	plugin.mu.Lock()
	_, requested := plugin.artRequests["req|device-art|"+state.AlbumArtUrl]
	plugin.mu.Unlock()
	if !requested {
		t.Fatal("expected an album art request to be recorded")
	}

	if len(dev.sent()) == 0 {
		t.Fatal("expected at least one packet sent to the device")
	}
	pkt := dev.sent()[0]
	if pkt.Type != "kdeconnect.mpris.request" {
		t.Fatalf("expected kdeconnect.mpris.request, got %s", pkt.Type)
	}
	var body MPRISRequest
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Player != "Spotify" || body.AlbumArtUrl != state.AlbumArtUrl {
		t.Fatalf("unexpected request body: %+v", body)
	}
}

func TestHandleIgnoresEmptyAlbumArtPayload(t *testing.T) {
	plugin := NewMPRISPlugin(nil, events.NewBus(log.Nop()), false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}
	dev := &recordingSender{id: "device-art-empty"}

	// A transferringAlbumArt packet with no payload must not crash and
	// must not attempt a download (RemoteIP() is nil in the test sender).
	pkt := newMPRISPacket(t, MPRISRequest{
		Player:               "Spotify",
		TransferringAlbumArt: true,
		AlbumArtUrl:          "kdeconnect:/artUri?kdeArtHash=1",
	})
	if err := plugin.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // let any goroutine finish
}

func TestStampAlbumArtMatchesCurrentTrack(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(4, events.TypeMprisUpdate)
	defer sub.Close()

	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}

	const urlA = "kdeconnect:/artUri?title=Song+A&kdeArtHash=111"
	const urlB = "kdeconnect:/artUri?title=Song+B&kdeArtHash=222"

	seed := func(player, title, art string) {
		plugin.mu.Lock()
		plugin.remoteStates["dev-art-race"] = &NowPlaying{Player: player, Title: title, AlbumArtUrl: art}
		plugin.mu.Unlock()
	}
	storedArt := func() string {
		plugin.mu.Lock()
		defer plugin.mu.Unlock()
		return plugin.remoteStates["dev-art-race"].AlbumArtUrl
	}

	// Positive: art arrives for the track still current — publish file://
	// against that track's metadata.
	seed("Spotify", "Song A", urlA)
	plugin.stampAlbumArt("dev-art-race", "Spotify", urlA, "file:///cache/a.jpg")
	select {
	case ev := <-sub.C:
		got, ok := ev.Payload.(*NowPlaying)
		if !ok {
			t.Fatalf("expected *NowPlaying payload, got %T", ev.Payload)
		}
		if got.Title != "Song A" || got.AlbumArtUrl != "file:///cache/a.jpg" {
			t.Fatalf("wrong attribution: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("expected mpris update for matching art")
	}
	if got := storedArt(); got != urlA {
		t.Fatalf("stored state must keep the kdeconnect: URL, got %q", got)
	}

	// Negative: track advanced to B while A's fetch was in flight — drop
	// A's bytes (the cache keeps them) and publish nothing.
	seed("Spotify", "Song B", urlB)
	plugin.stampAlbumArt("dev-art-race", "Spotify", urlA, "file:///cache/a.jpg")
	select {
	case ev := <-sub.C:
		t.Fatalf("stale art must not publish, got %#v", ev)
	case <-time.After(50 * time.Millisecond):
	}
	if got := storedArt(); got != urlB {
		t.Fatalf("B's art URL must be untouched, got %q", got)
	}

	// Negative: same art URL but a different player took over — drop.
	seed("YouTube", "Song A", urlA)
	plugin.stampAlbumArt("dev-art-race", "Spotify", urlA, "file:///cache/a.jpg")
	select {
	case ev := <-sub.C:
		t.Fatalf("other-player art must not publish, got %#v", ev)
	case <-time.After(50 * time.Millisecond):
	}

	// Negative: no state at all — drop without panicking.
	plugin.mu.Lock()
	delete(plugin.remoteStates, "dev-art-race")
	plugin.mu.Unlock()
	plugin.stampAlbumArt("dev-art-race", "Spotify", urlA, "file:///cache/a.jpg")
	select {
	case ev := <-sub.C:
		t.Fatalf("art with no state must not publish, got %#v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestPollRemoteStatesOnlyTargetsKnownPlayers(t *testing.T) {
	bus := events.NewBus(log.Nop())
	// The poller only emits while somebody listens for mpris.update;
	// subscribe so this test exercises the targeting logic itself.
	watch := bus.Subscribe(4, events.TypeMprisUpdate)
	defer watch.Close()
	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}

	withPlayer := &recordingSender{id: "device-with-player"}
	stoppedPlayer := &recordingSender{id: "device-stopped-player"}
	noPlayer := &recordingSender{id: "device-no-player"}

	// Seed cached remote state for the device with a known active player.
	state := MPRISRequest{Player: "Spotify", Title: "T", Artist: "A", IsPlaying: true}
	if err := plugin.Handle(context.Background(), withPlayer, newMPRISPacket(t, state)); err != nil {
		t.Fatal(err)
	}

	// Seed cached state for a device whose player is stopped/paused — the
	// poller must not keep refreshing it.
	stopped := MPRISRequest{Player: "Namida", Title: "S", Artist: "B", IsPlaying: false}
	if err := plugin.Handle(context.Background(), stoppedPlayer, newMPRISPacket(t, stopped)); err != nil {
		t.Fatal(err)
	}

	plugin.mu.Lock()
	plugin.devices[withPlayer.id] = withPlayer
	plugin.devices[stoppedPlayer.id] = stoppedPlayer
	plugin.devices[noPlayer.id] = noPlayer
	plugin.mu.Unlock()

	// Clear the recorded art-request packets from Handle so we can assert
	// exactly what the poller sends.
	withPlayer.sent()
	stoppedPlayer.sent()

	plugin.pollRemoteStates()

	sent := withPlayer.sent()
	if len(sent) == 0 {
		t.Fatal("expected poller to request state from device with known active player")
	}
	var body MPRISRequest
	if err := json.Unmarshal(sent[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if !body.RequestNowPlaying {
		t.Fatalf("expected requestNowPlaying=true in poll request, got %+v", body)
	}
	if body.Player != "Spotify" {
		t.Fatalf("expected poll request for player Spotify, got %q", body.Player)
	}
	if got := stoppedPlayer.sent(); len(got) != 0 {
		t.Fatalf("expected no poll request to device with stopped player, got %d packets", len(got))
	}
	if got := noPlayer.sent(); len(got) != 0 {
		t.Fatalf("expected no poll request to device without cached player, got %d packets", len(got))
	}
}

func newMPRISRawPacket(t *testing.T, body map[string]interface{}) *protocol.Packet {
	t.Helper()
	pkt, err := protocol.NewPacket("kdeconnect.mpris", body)
	if err != nil {
		t.Fatal(err)
	}
	return pkt
}

func TestHandlePrunesRemovedPlayer(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(4, events.TypeMprisUpdate)
	defer sub.Close()

	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}
	dev := &recordingSender{id: "device-prune"}

	state := MPRISRequest{Player: "Namida", Title: "Otonoke", Artist: "Creepy Nuts", IsPlaying: true}
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, state)); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub) // initial state event

	// The phone destroys the session: playerList no longer contains Namida.
	list := newMPRISPacket(t, MPRISRequest{PlayerList: []string{"Spotify"}})
	if err := plugin.Handle(context.Background(), dev, list); err != nil {
		t.Fatal(err)
	}

	if got := plugin.RemoteState(dev.ID()); got != nil {
		t.Fatalf("expected remote state to be pruned, got %+v", got)
	}
	plugin.mu.Lock()
	_, hasTracker := plugin.positionTrackers[dev.ID()]
	_, hasTime := plugin.remoteStateTimes[dev.ID()]
	plugin.mu.Unlock()
	if hasTracker {
		t.Fatal("expected position tracker to be pruned")
	}
	if hasTime {
		t.Fatal("expected remote state time to be pruned")
	}

	// Empty update published so watchers fall back to "no media playing".
	expectEvent(t, sub)
}

func TestHandlePrunesPlayerOnEmptyList(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(4, events.TypeMprisUpdate)
	defer sub.Close()

	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}
	dev := &recordingSender{id: "device-empty-list"}

	state := MPRISRequest{Player: "Namida", Title: "Otonoke", IsPlaying: true}
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, state)); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub) // initial state event

	// All sessions destroyed — Android sends an explicit empty playerList.
	// (MPRISRequest marshals []string{} to "playerList":[]; the omitempty tag
	// would drop the key, so inject a raw body to exercise the presence check.)
	empty := newMPRISRawPacket(t, map[string]interface{}{"playerList": []string{}})
	if err := plugin.Handle(context.Background(), dev, empty); err != nil {
		t.Fatal(err)
	}

	if got := plugin.RemoteState(dev.ID()); got != nil {
		t.Fatalf("expected remote state to be pruned, got %+v", got)
	}
	expectEvent(t, sub) // empty update published
}

func TestHandleKeepsListedPlayer(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(4, events.TypeMprisUpdate)
	defer sub.Close()

	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}
	dev := &recordingSender{id: "device-keep"}

	state := MPRISRequest{Player: "Spotify", Title: "T", IsPlaying: true}
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, state)); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub) // initial state event

	// playerList still contains the tracked player — state must survive.
	list := newMPRISPacket(t, MPRISRequest{PlayerList: []string{"Spotify", "Namida"}})
	if err := plugin.Handle(context.Background(), dev, list); err != nil {
		t.Fatal(err)
	}

	if got := plugin.RemoteState(dev.ID()); got == nil || got.Player != "Spotify" {
		t.Fatalf("expected state to survive for listed player, got %+v", got)
	}
	expectNoEvent(t, sub) // no spurious empty update
}

func TestPublishedEventHasAnchorAndPendingArt(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(4, events.TypeMprisUpdate)
	defer sub.Close()

	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}
	dev := testSender{id: "device-anchor"}

	before := time.Now().UnixMilli()
	state := MPRISRequest{
		Player:         "Metrolist",
		Title:          "Anchor Test",
		Pos:            42000,
		IsPlaying:      true,
		PlaybackStatus: "Playing",
		AlbumArtUrl:    "kdeconnect:/artUri?title=Anchor+Test&kdeArtHash=424242",
	}
	if err := plugin.Handle(context.Background(), dev, newMPRISPacket(t, state)); err != nil {
		t.Fatal(err)
	}

	var ev events.Event
	select {
	case ev = <-sub.C:
	case <-time.After(time.Second):
		t.Fatal("expected event")
	}
	pub, ok := ev.Payload.(*NowPlaying)
	if !ok {
		t.Fatalf("expected *NowPlaying payload, got %T", ev.Payload)
	}
	if pub.PosAnchorMs < before {
		t.Errorf("PosAnchorMs %d older than push start %d", pub.PosAnchorMs, before)
	}
	if pub.AlbumArtUrl != "" || !pub.ArtPending {
		t.Errorf("expected empty URL with ArtPending, got url=%q pending=%v", pub.AlbumArtUrl, pub.ArtPending)
	}

	// Serving paths agree with the published event.
	rs := plugin.RemoteState(dev.ID())
	if rs == nil || rs.AlbumArtUrl != "" || !rs.ArtPending {
		t.Errorf("RemoteState should hide unresolved art, got %+v", rs)
	}
	if rs.PosAnchorMs != pub.PosAnchorMs {
		t.Errorf("anchor mismatch: published %d, served %d", pub.PosAnchorMs, rs.PosAnchorMs)
	}
}

// Broadcast stamps the anchor on the same pointer cached in lastStates
// while DebugStatus reads that cached anchor under RLock from the IPC
// path. Hammer both concurrently: under -race any unsynchronized stamp
// is reported. The locked RLock read mirrors DebugStatus's access.
func TestBroadcastAnchorStampRace(t *testing.T) {
	bus := events.NewBus(log.Nop())
	plugin := NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, log.Nop())
	if plugin.watchCancel != nil {
		defer plugin.watchCancel()
	}

	state := &NowPlaying{Player: "Racer", Title: "T", Pos: 1000, IsPlaying: true}
	plugin.mu.Lock()
	plugin.lastStates["Racer"] = state
	plugin.mu.Unlock()

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				plugin.broadcast(state)
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				plugin.mu.RLock()
				_ = plugin.lastStates["Racer"].PosAnchorMs
				plugin.mu.RUnlock()
			}
		}()
	}
	wg.Wait()

	if state.PosAnchorMs == 0 {
		t.Error("expected broadcast to stamp PosAnchorMs")
	}
}

func TestCloseStopsWatchersAndStaleTimers(t *testing.T) {
	timer := time.AfterFunc(time.Hour, func() {})
	p := &MPRISPlugin{
		staleTimers:     map[string]*time.Timer{"dev": timer},
		staleGen:        map[string]uint64{"dev": 1},
		discoveryCancel: make(map[string]context.CancelFunc),
	}
	watchDone := make(chan struct{})
	p.watchCancel = func() { close(watchDone) }

	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(p.staleTimers) != 0 {
		t.Fatalf("stale timers after Close = %d, want 0", len(p.staleTimers))
	}
	if p.staleGen["dev"] != 2 {
		t.Fatalf("stale generation = %d, want 2", p.staleGen["dev"])
	}
	if timer.Stop() {
		t.Fatal("stale timer still armed after Close")
	}
	select {
	case <-watchDone:
	default:
		t.Fatal("watch context was not cancelled")
	}
}
