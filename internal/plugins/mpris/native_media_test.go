package mpris

import (
	"context"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
)

type fakeNativeMediaBackend struct {
	names       []string
	state       *NowPlaying
	actionCalls int
	actions     []string
}

func (b *fakeNativeMediaBackend) Players(context.Context) ([]string, error) { return b.names, nil }
func (b *fakeNativeMediaBackend) State(context.Context, string) (*NowPlaying, error) {
	copy := *b.state
	return &copy, nil
}
func (b *fakeNativeMediaBackend) Action(_ context.Context, _ string, action string, _, _ *int64, _ *int, _ *bool, _ string) error {
	b.actionCalls++
	b.actions = append(b.actions, action)
	switch action {
	case "Pause":
		b.state.IsPlaying = false
		b.state.PlaybackStatus = "Paused"
	case "Play":
		b.state.IsPlaying = true
		b.state.PlaybackStatus = "Playing"
	}
	return nil
}

func TestNativeMediaRefreshAndActionRouting(t *testing.T) {
	state := &NowPlaying{Player: "Music", Title: "Track", PlaybackStatus: "Playing", IsPlaying: true, Length: 90_000}
	backend := &fakeNativeMediaBackend{names: []string{"Music"}, state: state}
	p := NewMPRISPlugin(nil, events.NewBus(log.Nop()), false, config.MPRISConfig{}, log.Nop())
	if p.watchCancel != nil {
		defer p.watchCancel()
	}
	p.nativeMedia = backend
	p.refreshNativePlayers(context.Background())
	if p.resolvePlayer("Music") == nil || p.lastStates["Music"] == nil {
		t.Fatal("native player refresh did not register and cache Music")
	}
	got, err := p.playerState("Music")
	if err != nil || got.Title != "Track" {
		t.Fatalf("playerState(Music) = %+v, %v", got, err)
	}
	p.handleAction("Music", "Pause", nil, nil, nil, nil, "")
	if backend.actionCalls != 1 {
		t.Fatalf("native action calls = %d, want 1", backend.actionCalls)
	}
}

func TestNativeMusicPausesForCallAndResumesAfterward(t *testing.T) {
	state := &NowPlaying{Player: "Music", Title: "Track", PlaybackStatus: "Playing", IsPlaying: true, Length: 90_000}
	backend := &fakeNativeMediaBackend{names: []string{"Music"}, state: state}
	p := NewMPRISPlugin(nil, events.NewBus(log.Nop()), true, config.MPRISConfig{}, log.Nop())
	if p.watchCancel != nil {
		defer p.watchCancel()
	}
	p.nativeMedia = backend
	if p.resolvePlayer("Music") != nil {
		t.Fatal("test precondition: Music should not be discovered before the call")
	}
	p.handleTelephonyEvent(events.Event{Type: events.TypeTelephonyRinging})
	p.handleTelephonyEvent(events.Event{Type: events.TypeTelephonyTalking})
	if len(backend.actions) != 1 || backend.actions[0] != "Pause" {
		t.Fatalf("call actions = %v, want one Pause", backend.actions)
	}
	p.handleTelephonyEvent(events.Event{Type: events.TypeTelephonyCanceled})
	if len(backend.actions) != 2 || backend.actions[1] != "Play" {
		t.Fatalf("resume actions = %v, want Pause then Play", backend.actions)
	}
}
