package bluetooth

import (
	"context"
	"testing"
	"time"
)

func waitAvailability(t *testing.T, events <-chan bool) bool {
	t.Helper()
	select {
	case available := <-events:
		return available
	case <-time.After(time.Second):
		t.Fatal("availability callback did not fire")
		return false
	}
}

func TestAvailabilityHandlerReportsTransitions(t *testing.T) {
	reg := &fakeRegistrar{changes: make(chan bool, 8)}
	m := newTestManager(reg)
	defer m.Close()

	events := make(chan bool, 8)
	m.SetAvailabilityHandler(func(available bool) {
		events <- available
	})

	if err := m.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !waitAvailability(t, events) {
		t.Fatal("initial registration did not report available")
	}

	m.handleOwnerLoss()
	if waitAvailability(t, events) {
		t.Fatal("owner loss did not report unavailable")
	}

	// A second loss without a return is not a transition and must stay quiet.
	m.handleOwnerLoss()
	select {
	case available := <-events:
		t.Fatalf("duplicate owner loss fired availability=%v", available)
	case <-time.After(50 * time.Millisecond):
	}

	reg.changes <- true
	if !waitAvailability(t, events) {
		t.Fatal("owner return did not report available")
	}

	// Re-registering an already available profile must not duplicate the
	// callback; the daemon would otherwise restart reconnect loops.
	if err := m.registerProfile(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case available := <-events:
		t.Fatalf("redundant registration fired availability=%v", available)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestAvailabilityHandlerReplacesPrevious(t *testing.T) {
	reg := &fakeRegistrar{changes: make(chan bool, 4)}
	m := newTestManager(reg)
	defer m.Close()

	first := 0
	second := 0
	m.SetAvailabilityHandler(func(bool) { first++ })
	m.SetAvailabilityHandler(func(bool) { second++ })

	if err := m.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if first != 0 {
		t.Fatalf("replaced handler ran %d times", first)
	}
	if second != 1 {
		t.Fatalf("current handler ran %d times, want 1", second)
	}
}

func TestAvailabilityHandlerNotCalledAfterClose(t *testing.T) {
	reg := &fakeRegistrar{changes: make(chan bool, 4)}
	m := newTestManager(reg)
	events := make(chan bool, 4)
	m.SetAvailabilityHandler(func(available bool) {
		events <- available
	})

	if err := m.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !waitAvailability(t, events) {
		t.Fatal("initial registration did not report available")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	m.SetAvailabilityHandler(func(bool) {
		t.Error("availability handler ran after Close")
	})
	m.handleOwnerLoss()

	select {
	case available := <-events:
		t.Fatalf("availability callback fired after Close: %v", available)
	case <-time.After(50 * time.Millisecond):
	}
}
