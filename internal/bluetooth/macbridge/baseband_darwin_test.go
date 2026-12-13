//go:build darwin

package macbridge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/bethropolis/kcd/internal/log"
)

// connectFirstBridge builds a Bridge whose baseband seams are fakes. The
// dial gate is real, and no IOBluetooth object is touched.
func connectFirstBridge(connected func() bool, connect func(objc.ID, uint16, bool) int32) (*Bridge, *int) {
	calls := 0
	bridge := &Bridge{
		logger:    log.Nop(),
		api:       &runtimeAPI{},
		dialGate:  newDialGate(),
		callbacks: newCallbackTable(),
		claims:    NewAddressClaims(),
		conns:     make(map[uintptr]*RFCOMMConn),
		channels:  make(map[uintptr]string),
		devices:   make(map[uintptr]uintptr),
		early:     newEarlyData(64 << 10),
	}
	bridge.deviceIsConnected = func(objc.ID) bool { return connected() }
	bridge.basebandConnect = func(device objc.ID, timeout uint16, auth bool) int32 {
		calls++
		if connect != nil {
			return connect(device, timeout, auth)
		}
		return 0
	}
	return bridge, &calls
}

func always(value bool) func() bool { return func() bool { return value } }

func TestEnsureBasebandSkipsWhenConnected(t *testing.T) {
	bridge, calls := connectFirstBridge(always(true), nil)
	bridge.setLinkOwned("AA:BB:CC:DD:EE:FF", true)
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")

	if err := bridge.ensureBaseband(dial, 1); err != nil {
		t.Fatalf("ensureBaseband: %v", err)
	}
	if *calls != 0 {
		t.Fatalf("openConnection calls = %d, want 0 for a connected device", *calls)
	}
}

func TestEnsureBasebandRejectsLinkOpenedByAnotherClient(t *testing.T) {
	bridge, calls := connectFirstBridge(always(true), nil)
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")
	err := bridge.ensureBaseband(dial, 1)
	if !errors.Is(err, ErrLinkInherited) {
		t.Fatalf("err = %v, want ErrLinkInherited", err)
	}
	if *calls != 0 {
		t.Fatalf("openConnection calls = %d, want 0", *calls)
	}
}

func TestEnsureBasebandConnectsDisconnectedDevice(t *testing.T) {
	connected := false
	var gotTimeout uint16
	var gotAuth bool
	bridge, calls := connectFirstBridge(func() bool { return connected }, func(_ objc.ID, timeout uint16, auth bool) int32 {
		gotTimeout = timeout
		gotAuth = auth
		connected = true
		return 0
	})
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")

	if err := bridge.ensureBaseband(dial, 1); err != nil {
		t.Fatalf("ensureBaseband: %v", err)
	}
	if *calls != 1 {
		t.Fatalf("openConnection calls = %d, want 1", *calls)
	}
	if gotTimeout != basebandPageTimeout {
		t.Fatalf("page timeout = %d, want %d", gotTimeout, basebandPageTimeout)
	}
	if gotAuth {
		t.Fatal("authentication must be disabled: the OS bond already authenticated the link")
	}
}

func TestEnsureBasebandFailsOnNonzeroStatus(t *testing.T) {
	bridge, _ := connectFirstBridge(always(false), func(objc.ID, uint16, bool) int32 { return 42 })
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")

	err := bridge.ensureBaseband(dial, 1)
	if !errors.Is(err, ErrConnectFirst) {
		t.Fatalf("ensureBaseband = %v, want ErrConnectFirst", err)
	}
}

func TestEnsureBasebandFailsWhenStillDisconnected(t *testing.T) {
	bridge, _ := connectFirstBridge(always(false), nil)
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")

	err := bridge.ensureBaseband(dial, 1)
	if !errors.Is(err, ErrConnectFirst) {
		t.Fatalf("ensureBaseband = %v, want ErrConnectFirst; status 0 alone is not proof of a link", err)
	}
}

func TestEnsureBasebandSkipsSelectorOnCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	bridge, calls := connectFirstBridge(always(false), nil)
	dial := newDialState(ctx, "AA:BB:CC:DD:EE:FF")

	if err := bridge.ensureBaseband(dial, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("ensureBaseband = %v, want context.Canceled", err)
	}
	if *calls != 0 {
		t.Fatalf("openConnection calls = %d, want 0 after cancellation", *calls)
	}
}

func TestEnsureBasebandCancellationAfterSynchronousCallPreventsSDP(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	bridge, calls := connectFirstBridge(always(false), func(objc.ID, uint16, bool) int32 {
		// The selector is synchronous: the caller may cancel while it runs.
		cancel()
		return 0
	})
	dial := newDialState(ctx, "AA:BB:CC:DD:EE:FF")

	err := bridge.ensureBaseband(dial, 1)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ensureBaseband = %v, want context.Canceled", err)
	}
	if *calls != 1 {
		t.Fatalf("openConnection calls = %d, want exactly the one in-flight call", *calls)
	}
}

func TestEnsureBasebandConcurrentDialsSerialize(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 2)
	bridge, calls := connectFirstBridge(always(false), func(objc.ID, uint16, bool) int32 {
		entered <- struct{}{}
		<-release
		return 0
	})
	neverCloses := make(chan struct{})

	results := make(chan error, 2)
	for range 2 {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// The gate is what serializes dials; ensureBaseband itself is
			// called only by the gate owner.
			if err := bridge.dialGate.acquire(ctx, neverCloses); err != nil {
				results <- err
				return
			}
			defer bridge.dialGate.release()
			results <- bridge.ensureBaseband(newDialState(ctx, "AA:BB:CC:DD:EE:FF"), 1)
		}()
	}

	<-entered
	select {
	case <-entered:
		t.Fatal("two baseband opens ran concurrently")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if err := <-results; !errors.Is(err, ErrConnectFirst) {
			t.Fatalf("ensureBaseband = %v, want ErrConnectFirst", err)
		}
	}
	if *calls != 2 {
		t.Fatalf("openConnection calls = %d, want 2 sequential opens", *calls)
	}
}
