//go:build darwin

package macbridge

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// powerRegFake stands in for the native observer registration. Its unregister
// counts calls so tests can prove the observer is removed exactly once.
type powerRegFake struct {
	mu         sync.Mutex
	registers  int
	unregister int
}

func (f *powerRegFake) register() (func(), error) {
	f.mu.Lock()
	f.registers++
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.unregister++
		f.mu.Unlock()
	}, nil
}

func (f *powerRegFake) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.registers, f.unregister
}

// powerTestBridge builds a Bridge on the inline loop with a fake power
// registration and a controller that reports powered on.
func powerTestBridge(loop Loop) (*Bridge, *powerRegFake) {
	bridge, _ := newCloseTestBridge(loop, "AA:BB:CC:DD:EE:FF")
	reg := &powerRegFake{}
	bridge.powerRegister = reg.register
	bridge.api.powerState = func() int32 { return 1 }
	return bridge, reg
}

func mustReadEvent(t *testing.T, events <-chan PowerEvent) PowerEvent {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a power event")
		return PowerEvent{}
	}
}

func mustNoEvent(t *testing.T, events <-chan PowerEvent) {
	t.Helper()
	select {
	case event, ok := <-events:
		if ok {
			t.Fatalf("unexpected power event %+v", event)
		}
		t.Fatal("power channel closed unexpectedly")
	default:
	}
}

// waitClosed drains until the subscription goroutine closes the channel; the
// unsubscribe (and any fake unregister) runs before the close, so returning
// from here makes the unregister count stable.
func waitClosed(t *testing.T, events <-chan PowerEvent) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for the power channel to close")
		}
	}
}

func TestPowerOffFailsPendingDialsAndClearsOwnership(t *testing.T) {
	const addr = "AA:BB:CC:DD:EE:FF"
	loop := newInlineLoop()
	defer loop.Close()
	bridge, _ := powerTestBridge(loop)

	bridge.setLinkOwned(addr, true)
	bridge.setLinkOwned("11:22:33:44:55:66", true)

	sdpDial := newDialState(context.Background(), addr)
	openDial := newDialState(context.Background(), addr)
	pendingDial := newDialState(context.Background(), addr)
	bridge.mu.Lock()
	bridge.sdpDial = sdpDial
	bridge.openDial = openDial
	bridge.sdpPendingOpen = pendingDial
	bridge.sdpPendingChannel = 9
	bridge.sdpPendingID = 7
	closeWait := make(chan struct{})
	bridge.closing[0] = closeWait
	bridge.closingAddr[0] = addr
	bridge.mu.Unlock()

	bridge.handlePowerTransition(false)

	for name, dial := range map[string]*dialState{"sdp": sdpDial, "open": openDial, "pending": pendingDial} {
		result, ok := dial.take()
		if !ok {
			t.Fatalf("%s dial published no result on power-off", name)
		}
		if !errors.Is(result.err, ErrNotPowerOn) {
			t.Fatalf("%s dial err = %v, want ErrNotPowerOn", name, result.err)
		}
	}
	bridge.mu.Lock()
	owned := len(bridge.linkOwned)
	sdpLeft := bridge.sdpDial
	openLeft := bridge.openDial
	pendingLeft := bridge.sdpPendingOpen
	pendingID := bridge.sdpPendingID
	_, waitLeft := bridge.closing[0]
	bridge.mu.Unlock()
	if owned != 0 {
		t.Fatalf("linkOwned entries = %d after power-off, want all cleared", owned)
	}
	if sdpLeft != nil || openLeft != nil || pendingLeft != nil || pendingID != 0 {
		t.Fatalf("pending dial state left after power-off: sdp=%v open=%v pending=%v pendingID=%d", sdpLeft != nil, openLeft != nil, pendingLeft != nil, pendingID)
	}
	if waitLeft {
		t.Fatal("SDP close-wait registration survived power-off")
	}
	select {
	case <-closeWait:
	default:
		t.Fatal("SDP close wait was not woken on power-off")
	}
	// The per-address ownership record is forgotten, and the bridge now
	// treats every later link as post-power-cycle rather than inherited.
	bridge.mu.Lock()
	recorded := bridge.linkOwned[addr]
	cycled := bridge.powerCycled
	bridge.mu.Unlock()
	if recorded || !cycled {
		t.Fatalf("after power-off: recorded ownership = %t, powerCycled = %t; want false, true", recorded, cycled)
	}
}

func TestPowerTransitionsEmitAndDeduplicate(t *testing.T) {
	loop := newInlineLoop()
	defer loop.Close()
	bridge, reg := powerTestBridge(loop)

	events, stop, err := bridge.WatchPowerTransitions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if registers, _ := reg.counts(); registers != 1 {
		t.Fatalf("observer registrations = %d, want 1", registers)
	}
	initial := mustReadEvent(t, events)
	if initial.Kind != PowerUp || initial.Reason != "power" {
		t.Fatalf("initial event = %+v, want PowerUp/power", initial)
	}

	// The framework replays the current state to new observers; with the
	// seeded state already on, the replay must not emit a second event.
	// postPowerTransition also proves handling is routed through the loop.
	bridge.postPowerTransition(true)
	mustNoEvent(t, events)

	bridge.postPowerTransition(false)
	if event := mustReadEvent(t, events); event.Kind != PowerDown {
		t.Fatalf("power-off event = %+v, want PowerDown", event)
	}
	bridge.handlePowerTransition(false)
	mustNoEvent(t, events)

	bridge.handlePowerTransition(true)
	if event := mustReadEvent(t, events); event.Kind != PowerUp {
		t.Fatalf("power-on event = %+v, want PowerUp", event)
	}

	stop()
	waitClosed(t, events)
	if registers, unregisters := reg.counts(); registers != 1 || unregisters != 1 {
		t.Fatalf("registrations/unregisters = %d/%d, want 1/1 after cancel", registers, unregisters)
	}
}

func TestWatchPowerCancelUnregistersAndResubscribeRegistersAgain(t *testing.T) {
	loop := newInlineLoop()
	defer loop.Close()
	bridge, reg := powerTestBridge(loop)

	events, stop, err := bridge.WatchPower(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if event := mustReadEvent(t, events); event.Kind != PowerUp {
		t.Fatalf("initial event = %+v, want PowerUp", event)
	}
	stop()
	stop()
	waitClosed(t, events)
	if registers, unregisters := reg.counts(); registers != 1 || unregisters != 1 {
		t.Fatalf("registrations/unregisters = %d/%d, want 1/1 after double cancel", registers, unregisters)
	}

	events, stop, err = bridge.WatchPower(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if event := mustReadEvent(t, events); event.Kind != PowerUp {
		t.Fatalf("second subscription initial event = %+v, want PowerUp", event)
	}
	stop()
	waitClosed(t, events)
	if registers, unregisters := reg.counts(); registers != 2 || unregisters != 2 {
		t.Fatalf("registrations/unregisters = %d/%d, want 2/2 after resubscribe and cancel", registers, unregisters)
	}
}

func TestWatchPowerReportsBridgeLoss(t *testing.T) {
	loop := newInlineLoop()
	bridge, _ := powerTestBridge(loop)

	events, stop, err := bridge.WatchPower(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if event := mustReadEvent(t, events); event.Kind != PowerUp {
		t.Fatalf("initial event = %+v, want PowerUp", event)
	}
	if err := loop.Close(); err != nil {
		t.Fatal(err)
	}
	event := mustReadEvent(t, events)
	if event.Kind != PowerDown || event.Reason != "bridge" {
		t.Fatalf("bridge-loss event = %+v, want PowerDown/bridge", event)
	}
	waitClosed(t, events)
}

func TestDialFailsFastWhenPowerOff(t *testing.T) {
	loop := newInlineLoop()
	defer loop.Close()
	bridge, _ := powerTestBridge(loop)
	// Deliberately no dialGate: the power check must return before the gate
	// is touched, so a nil gate proves the ordering if this returns cleanly.

	events, stop, err := bridge.WatchPowerTransitions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	_ = mustReadEvent(t, events)
	bridge.handlePowerTransition(false)
	_ = mustReadEvent(t, events)

	_, err = bridge.Dial(context.Background(), "AA:BB:CC:DD:EE:FF")
	if !errors.Is(err, ErrNotPowerOn) {
		t.Fatalf("Dial with controller off = %v, want ErrNotPowerOn", err)
	}

	bridge.handlePowerTransition(true)
	_ = mustReadEvent(t, events)
	if err := bridge.powerLossErr(); err != nil {
		t.Fatalf("powerLossErr after power-on = %v, want nil", err)
	}
}

func TestPowerLossErrWithoutSubscriptionIsNil(t *testing.T) {
	loop := newInlineLoop()
	defer loop.Close()
	bridge, _ := powerTestBridge(loop)
	if err := bridge.powerLossErr(); err != nil {
		t.Fatalf("powerLossErr without a subscription = %v, want nil (no claim made)", err)
	}
}
