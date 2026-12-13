//go:build darwin

package macbridge

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/bethropolis/kcd/internal/log"
)

// inlineLoop runs posted jobs synchronously, standing in for the CFRunLoop
// thread without Objective-C.
type inlineLoop struct {
	mu     sync.Mutex
	closed bool
	done   chan struct{}
}

func newInlineLoop() *inlineLoop { return &inlineLoop{done: make(chan struct{})} }

func (l *inlineLoop) Post(fn func()) error {
	l.mu.Lock()
	closed := l.closed
	l.mu.Unlock()
	if closed {
		return ErrBridgeClosed
	}
	fn()
	return nil
}

func (l *inlineLoop) PostBeforeRun(fn func()) error { return l.Post(fn) }

func (l *inlineLoop) PostWait(_ context.Context, fn func()) error { return l.Post(fn) }

func (l *inlineLoop) Done() <-chan struct{} { return l.done }

func (l *inlineLoop) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed {
		l.closed = true
		close(l.done)
	}
	return nil
}

func newCloseTestBridge(loop Loop, address string) (*Bridge, uintptr) {
	// Channel id 0 keeps the ObjC cache release calls no-ops, like the other
	// fake-cache tests: a nonzero id would send release to an invalid pointer.
	const id uintptr = 0
	bridge := &Bridge{
		logger:       log.Nop(),
		api:          &runtimeAPI{},
		loop:         loop,
		callbacks:    newCallbackTable(),
		claims:       NewAddressClaims(),
		conns:        make(map[uintptr]*RFCOMMConn),
		channels:     map[uintptr]string{id: address},
		devices:      make(map[uintptr]uintptr),
		closing:      make(map[uintptr]chan struct{}),
		closingAddr:  make(map[uintptr]string),
		closeTimeout: 2 * time.Second,
	}
	return bridge, id
}

func TestWaitChannelCloseReturnsWhenNothingPending(t *testing.T) {
	loop := newInlineLoop()
	defer loop.Close()
	bridge, _ := newCloseTestBridge(loop, "AA:BB:CC:DD:EE:FF")

	if err := bridge.waitChannelClose(context.Background(), "AA:BB:CC:DD:EE:FF"); err != nil {
		t.Fatalf("waitChannelClose: %v", err)
	}
}

func TestWaitChannelCloseBlocksUntilCallback(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	loop := newInlineLoop()
	defer loop.Close()
	bridge, id := newCloseTestBridge(loop, address)
	closeWait := bridge.beginChannelClose(id, address)
	if closeWait == nil {
		t.Fatal("beginChannelClose returned nil for a known channel")
	}

	returned := make(chan error, 1)
	go func() { returned <- bridge.waitChannelClose(context.Background(), address) }()

	select {
	case err := <-returned:
		t.Fatalf("waitChannelClose returned early: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	// The native close callback path.
	bridge.handleChannelClosed(objc.ID(id))

	select {
	case err := <-returned:
		if err != nil {
			t.Fatalf("waitChannelClose: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waitChannelClose did not wake after the close callback")
	}
}

func TestWaitChannelCloseHonorsContext(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	loop := newInlineLoop()
	defer loop.Close()
	bridge, id := newCloseTestBridge(loop, address)
	if bridge.beginChannelClose(id, address) == nil {
		t.Fatal("beginChannelClose returned nil for a known channel")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	if err := bridge.waitChannelClose(ctx, address); err == nil {
		t.Fatal("waitChannelClose ignored the expired context")
	}
}

func TestForgetChannelClosesRegistrationOnce(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	loop := newInlineLoop()
	defer loop.Close()
	bridge, id := newCloseTestBridge(loop, address)
	closeWait := bridge.beginChannelClose(id, address)

	bridge.forgetChannel(id)
	bridge.forgetChannel(id)

	select {
	case <-closeWait:
	case <-time.After(time.Second):
		t.Fatal("forgetChannel did not close the wait registration")
	}
	bridge.mu.Lock()
	pending := len(bridge.closing)
	bridge.mu.Unlock()
	if pending != 0 {
		t.Fatalf("closing entries = %d, want 0", pending)
	}
}

func TestBeginChannelCloseIgnoresForgottenChannel(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	loop := newInlineLoop()
	defer loop.Close()
	bridge, id := newCloseTestBridge(loop, address)
	bridge.forgetChannel(id)

	if got := bridge.beginChannelClose(id, address); got != nil {
		t.Fatal("beginChannelClose registered a channel that is already forgotten")
	}
}

func TestCloseChannelFallsBackAfterLostCallback(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	loop := newInlineLoop()
	defer loop.Close()
	bridge, id := newCloseTestBridge(loop, address)
	bridge.closeTimeout = 20 * time.Millisecond
	channel := &darwinChannel{bridge: bridge, id: id, mtu: 990}

	started := time.Now()
	if err := channel.CloseChannel(); err != nil {
		t.Fatalf("CloseChannel: %v", err)
	}
	if elapsed := time.Since(started); elapsed < bridge.closeTimeout {
		t.Fatalf("CloseChannel returned after %s without waiting for the bounded timeout", elapsed)
	}
	bridge.mu.Lock()
	pending := len(bridge.closing)
	_, known := bridge.channels[id]
	bridge.mu.Unlock()
	if pending != 0 || known {
		t.Fatalf("timeout fallback left closing=%d known=%t", pending, known)
	}
}

func TestPendingRFCOMMOpenStartsAfterL2CAPClose(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	loop := newInlineLoop()
	defer loop.Close()
	bridge, id := newCloseTestBridge(loop, address)
	dial := newDialState(context.Background(), address)
	bridge.sdpPendingOpen = dial
	bridge.sdpPendingChannel = 9
	bridge.sdpPendingID = id

	bridge.handleL2CAPClosed(objc.ID(id))

	if bridge.openDial != dial {
		t.Fatal("RFCOMM open did not start after the SDP channel closed")
	}
	if bridge.sdpPendingOpen != nil || bridge.sdpPendingID != 0 {
		t.Fatal("pending open state was not cleared")
	}
}

// A cancelled, never-opened SDP channel must not leave a closing wait
// registered: no closed callback will ever arrive for it, and the entry
// would block every later dial to the address. With the fake id 0 the native
// close itself is a no-op; this pins the state hygiene around it.
func TestCloseSDPChannelClearsOpenedState(t *testing.T) {
	loop := newInlineLoop()
	defer loop.Close()
	bridge, _ := newCloseTestBridge(loop, "AA:BB:CC:DD:EE:FF")

	bridge.mu.Lock()
	bridge.sdpOpened = true
	bridge.mu.Unlock()
	bridge.closeSDPChannel("AA:BB:CC:DD:EE:FF")

	bridge.mu.Lock()
	opened := bridge.sdpOpened
	channel := bridge.sdpChannel
	pending := len(bridge.closing)
	bridge.mu.Unlock()
	if opened || channel != 0 || pending != 0 {
		t.Fatalf("after close: opened=%t channel=%v closing=%d", opened, channel, pending)
	}
}

// Close with a dial still waiting on SDP must fail the attempt and return
// without hanging on the pending native closes: the SDP channel close is
// issued inside Close's loop job, and its wait is bounded by Close itself.
func TestCloseFailsPendingSDPDial(t *testing.T) {
	loop := newInlineLoop()
	bridge, _ := newCloseTestBridge(loop, "AA:BB:CC:DD:EE:FF")
	bridge.writes = newWriteRegistry()
	// Keep the fake channel id out of the native-close job.
	bridge.mu.Lock()
	bridge.channels = make(map[uintptr]string)
	bridge.mu.Unlock()
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")
	bridge.mu.Lock()
	bridge.sdpDial = dial
	bridge.mu.Unlock()

	done := make(chan error, 1)
	go func() { done <- bridge.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close hung with a pending SDP dial")
	}

	bridge.mu.Lock()
	pending := bridge.sdpDial
	bridge.mu.Unlock()
	if pending != nil {
		t.Fatal("Close left the SDP dial installed")
	}
	if _, ok := dial.take(); ok {
		t.Fatal("cancelled dial published a claimable result")
	}
}

func TestCloseIfKnownSkipsForgottenChannel(t *testing.T) {
	b := &Bridge{channels: map[uintptr]string{7: "AA:BB:CC:DD:EE:FF"}}
	calls := 0
	closeFn := func(objc.ID) { calls++ }

	if !b.closeIfKnown(7, closeFn) || calls != 1 {
		t.Fatalf("known channel: calls = %d, want 1", calls)
	}
	delete(b.channels, 7) // rfcommChannelClosed already ran forgetChannel
	if b.closeIfKnown(7, closeFn) || calls != 1 {
		t.Fatalf("forgotten channel must not be messaged: calls = %d, want 1", calls)
	}
}
