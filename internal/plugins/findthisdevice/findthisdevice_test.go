package findthisdevice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/sysexec"
	"github.com/bethropolis/kcd/internal/testutil"
)

// ringRunner records player invocations instead of spawning them, so tests
// never play the real alarm sound. afplay fails so the darwin loop stops
// after one attempt instead of repeating until its deadline.
type ringRunner struct {
	calls chan string
}

func (r *ringRunner) LookPath(name string) (string, error) {
	switch name {
	case "wpctl", "paplay", "play", "aplay":
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (r *ringRunner) Output(context.Context, string, ...string) ([]byte, error) {
	return []byte("Volume: 0.40"), nil
}

func (r *ringRunner) Run(_ context.Context, name string, _ ...string) ([]byte, error) {
	r.calls <- name
	if name == "afplay" {
		return nil, errors.New("fake afplay failure")
	}
	return nil, nil
}

func (*ringRunner) RunInput(context.Context, string, string, ...string) ([]byte, error) {
	return nil, nil
}

func TestFindThisDevicePlugin_SingleFlight(t *testing.T) {
	soundPath := filepath.Join(t.TempDir(), "ring.ogg")
	if err := os.WriteFile(soundPath, []byte("fake"), 0600); err != nil {
		t.Fatal(err)
	}
	origCandidates := alarmSoundCandidates
	alarmSoundCandidates = []string{soundPath}
	t.Cleanup(func() { alarmSoundCandidates = origCandidates })

	runner := &ringRunner{calls: make(chan string, 8)}
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(4, events.TypeRingReceived)
	defer sub.Close()
	p := NewFindThisDevicePlugin(bus, log.Nop(), sysexec.New(runner))
	dev := testutil.NewFakeSender("dev1")

	pkt, err := protocol.NewPacket("kdeconnect.findmyphone.request", map[string]any{})
	if err != nil {
		t.Fatalf("NewPacket: %v", err)
	}

	p.playing.Store(true)
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle returned error when playing: %v", err)
	}
	select {
	case name := <-runner.calls:
		t.Fatalf("duplicate ring while playing spawned player %q", name)
	default:
	}

	p.playing.Store(false)
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle returned error when idle: %v", err)
	}
	testutil.ExpectEvent(t, sub, events.TypeRingReceived, 2*time.Second)

	wantPlayer := "paplay"
	if runtime.GOOS == "darwin" {
		wantPlayer = "afplay"
	}
	select {
	case name := <-runner.calls:
		if name != wantPlayer {
			t.Fatalf("ring spawned player %q, want %q", name, wantPlayer)
		}
	default:
		t.Fatalf("ring spawned no player, want %q", wantPlayer)
	}
	select {
	case name := <-runner.calls:
		t.Fatalf("ring spawned extra player %q, want exactly one attempt", name)
	default:
	}
}
