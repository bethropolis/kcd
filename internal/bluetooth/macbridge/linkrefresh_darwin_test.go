//go:build darwin

package macbridge

import (
	"context"
	"errors"
	"testing"

	"github.com/bethropolis/kcd/internal/log"
)

func refreshBridge(connected bool, connErr, tearErr error, holdLink0 ...bool) (*Bridge, *int, *int) {
	connCalls, tearCalls := 0, 0
	holdLink := len(holdLink0) > 0 && holdLink0[0]
	b := &Bridge{
		logger: log.Nop(),
		linkConnected: func(context.Context, string) (bool, error) {
			connCalls++
			return connected, connErr
		},
		linkTeardown: func(context.Context, string) error {
			tearCalls++
			if tearErr == nil && !holdLink {
				connected = false
			}
			return tearErr
		},
	}
	return b, &connCalls, &tearCalls
}

func TestRefreshInheritedLinkLeavesOwnedLinkAlone(t *testing.T) {
	b, conn, tear := refreshBridge(true, nil, nil)
	const addr = "AA:BB:CC:DD:EE:FF"
	if err := b.refreshInheritedLink(context.Background(), addr); err != nil {
		t.Fatal(err)
	}
	if *tear != 1 {
		t.Fatalf("teardown calls = %d, want 1 for an inherited link", *tear)
	}
	b.setLinkOwned(addr, true)
	for i := 0; i < 3; i++ {
		if err := b.refreshInheritedLink(context.Background(), addr); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if *tear != 1 || *conn != 2 {
		t.Fatalf("teardown calls = %d, connected checks = %d; an owned link must not be re-checked (2 = before and after the one teardown)", *tear, *conn)
	}
	b.setLinkOwned(addr, false)
	if err := b.refreshInheritedLink(context.Background(), addr); err != nil {
		t.Fatal(err)
	}
	if *conn != 3 {
		t.Fatalf("connected checks = %d, want 3: once ownership is cleared (power-off) the state is read again", *conn)
	}
}

func TestRefreshInheritedLinkSkipsDisconnected(t *testing.T) {
	b, _, tear := refreshBridge(false, nil, nil)
	if err := b.refreshInheritedLink(context.Background(), "AA:BB:CC:DD:EE:FF"); err != nil {
		t.Fatal(err)
	}
	if *tear != 0 {
		t.Fatalf("teardown calls = %d, want 0 for a link this bridge will open itself", *tear)
	}
}

func TestRefreshInheritedLinkFailureConsumesGeneration(t *testing.T) {
	b, _, tear := refreshBridge(true, nil, errors.New("boom"))
	err := b.refreshInheritedLink(context.Background(), "AA:BB:CC:DD:EE:FF")
	if !errors.Is(err, ErrLinkRefresh) {
		t.Fatalf("err = %v, want ErrLinkRefresh", err)
	}
	// The failed teardown consumed this generation's one refresh: the next
	// dial fails fast instead of tearing the link down again.
	_ = b.refreshInheritedLink(context.Background(), "AA:BB:CC:DD:EE:FF")
	if *tear != 1 {
		t.Fatalf("teardown calls = %d, want 1 (bounded to one per availability generation)", *tear)
	}
}

func TestRefreshInheritedLinkOncePerAvailabilityGeneration(t *testing.T) {
	b, _, tear := refreshBridge(true, nil, nil, true)
	const addr = "AA:BB:CC:DD:EE:FF"
	if err := b.refreshInheritedLink(context.Background(), addr); !errors.Is(err, ErrLinkRefresh) {
		t.Fatalf("first err = %v, want ErrLinkRefresh (link held by another client)", err)
	}
	if err := b.refreshInheritedLink(context.Background(), addr); !errors.Is(err, ErrLinkRefresh) {
		t.Fatalf("second err = %v, want ErrLinkRefresh without another teardown", err)
	}
	if *tear != 1 {
		t.Fatalf("teardown calls = %d, want 1 within one generation", *tear)
	}
	b.bumpAvailabilityGeneration()
	_ = b.refreshInheritedLink(context.Background(), addr)
	if *tear != 2 {
		t.Fatalf("teardown calls = %d, want 2 after a new generation (power-on)", *tear)
	}
}

func TestRefreshInheritedLinkStateLookupError(t *testing.T) {
	b, _, tear := refreshBridge(false, errors.New("no device"), nil)
	if err := b.refreshInheritedLink(context.Background(), "AA:BB:CC:DD:EE:FF"); !errors.Is(err, ErrLinkRefresh) {
		t.Fatalf("err = %v, want ErrLinkRefresh", err)
	}
	if *tear != 0 {
		t.Fatal("teardown must not run when the link state is unknown")
	}
}

func TestRefreshInheritedLinkReportsLinkHeldByAnotherClient(t *testing.T) {
	b, _, _ := refreshBridge(true, nil, nil, true)
	err := b.refreshInheritedLink(context.Background(), "AA:BB:CC:DD:EE:FF")
	if !errors.Is(err, ErrLinkRefresh) {
		t.Fatalf("err = %v, want ErrLinkRefresh when the link survives the close", err)
	}
}

func TestPowerCycledBridgeDoesNotRefreshOrRejectLinks(t *testing.T) {
	b, conn, tear := refreshBridge(true, nil, nil, true)
	b.powerCycled = true
	if err := b.refreshInheritedLink(context.Background(), "AA:BB:CC:DD:EE:FF"); err != nil {
		t.Fatalf("refresh after power cycle: %v", err)
	}
	if *tear != 0 || *conn != 0 {
		t.Fatalf("teardown = %d, state reads = %d; a power cycle left no inherited link to close", *tear, *conn)
	}
	if !b.linkIsOwned("AA:BB:CC:DD:EE:FF") {
		t.Fatal("link must not be treated as inherited after a power cycle")
	}
}

func TestOwnedLinkSurvivesConsumedRefreshGeneration(t *testing.T) {
	// Regression: a dial that fails after this bridge opened the link (phone
	// service not registered) leaves the link up and owned. The next attempt
	// must not be rejected as an inherited link after the generation's one
	// refresh was already spent.
	b, _, tear := refreshBridge(true, nil, nil, true)
	const addr = "AA:BB:CC:DD:EE:FF"
	b.claimRefreshGeneration(addr)
	b.setLinkOwned(addr, true)
	if err := b.refreshInheritedLink(context.Background(), addr); err != nil {
		t.Fatalf("owned link rejected: %v", err)
	}
	if *tear != 0 {
		t.Fatalf("teardown calls = %d, want 0", *tear)
	}
}
