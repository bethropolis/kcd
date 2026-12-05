package bluetooth

import (
	"errors"
	"testing"
	"time"
)

func TestAlreadyConnectedError(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{errors.New("org.bluez.Error.AlreadyExists: Already Exists"), true},
		{errors.New("br-connection-already-connected"), true},
		{errors.New("org.bluez.Error.Failed: br-connection-already-connected"), true},
		{errors.New("org.bluez.Error.Failed: page timeout"), false},
		{nil, false},
	}
	for _, test := range tests {
		if got := alreadyConnectedError(test.err); got != test.want {
			t.Errorf("alreadyConnectedError(%v) = %v, want %v", test.err, got, test.want)
		}
	}
}

func TestRouteLinkReplacesStaleInbound(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	old := &Link{Address: address}
	m := &Manager{
		links:     map[string]*Link{address: old},
		pending:   make(map[string]chan *Link),
		abandoned: make(map[string]chan *Link),
		handler:   func(*Link) {},
	}
	link := &Link{Address: address}
	deliverTo, replaced, handler, drop := m.routeLink(address, link, nil, nil)
	if drop || deliverTo != nil || replaced != old || handler == nil {
		t.Fatalf("routeLink = (deliverTo=%v, replaced=%v, handler=%v, drop=%v), want inbound replacement",
			deliverTo, replaced, handler != nil, drop)
	}
	if m.links[address] != link {
		t.Fatal("routeLink did not install the new link")
	}
}

func TestRouteLinkDropsLateAttempt(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	stale := make(chan *Link, 1)
	current := make(chan *Link, 1)
	m := &Manager{
		links:     make(map[string]*Link),
		pending:   map[string]chan *Link{address: current},
		abandoned: make(map[string]chan *Link),
	}
	link := &Link{Address: address}
	_, _, _, drop := m.routeLink(address, link, stale, nil)
	if !drop {
		t.Fatal("routeLink accepted a late link for a superseded attempt")
	}
	if m.links[address] != nil {
		t.Fatal("routeLink installed a dropped link")
	}
}

func TestRouteLinkDeliversAbandonedAttempt(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	wait := make(chan *Link, 1)
	m := &Manager{
		links:     make(map[string]*Link),
		pending:   make(map[string]chan *Link),
		abandoned: map[string]chan *Link{address: wait},
	}
	link := &Link{Address: address}
	deliverTo, replaced, handler, drop := m.routeLink(address, link, wait, nil)
	if drop || deliverTo != wait || replaced != nil || handler != nil {
		t.Fatalf("routeLink = (deliverTo=%v, replaced=%v, handler=%v, drop=%v), want the abandoned drain",
			deliverTo, replaced, handler != nil, drop)
	}
	if m.links[address] != nil {
		t.Fatal("routeLink installed an abandoned link")
	}
}

func TestRouteLinkAbandonedDeliveryKeepsLiveLink(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	active := &Link{Address: address}
	wait := make(chan *Link, 1)
	m := &Manager{
		links:     map[string]*Link{address: active},
		pending:   make(map[string]chan *Link),
		abandoned: map[string]chan *Link{address: wait},
	}
	link := &Link{Address: address}
	deliverTo, replaced, handler, drop := m.routeLink(address, link, wait, nil)
	if drop || deliverTo != wait || replaced != nil || handler != nil {
		t.Fatalf("routeLink = (deliverTo=%v, replaced=%v, handler=%v, drop=%v), want the abandoned drain without replacement",
			deliverTo, replaced, handler != nil, drop)
	}
	if m.links[address] != active {
		t.Fatal("abandoned delivery replaced the live link")
	}
}

func TestRouteLinkPendingAbandonedKeepsLiveLink(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	active := &Link{Address: address}
	wait := make(chan *Link, 1)
	m := &Manager{
		links:     map[string]*Link{address: active},
		pending:   make(map[string]chan *Link),
		abandoned: map[string]chan *Link{address: wait},
	}
	link := &Link{Address: address}
	deliverTo, replaced, handler, drop := m.routeLink(address, link, wait, nil)
	if drop || deliverTo != wait || replaced != nil || handler != nil {
		t.Fatalf("routeLink = (deliverTo=%v, replaced=%v, handler=%v, drop=%v), want the abandoned drain without replacement",
			deliverTo, replaced, handler != nil, drop)
	}
	if m.links[address] != active {
		t.Fatal("abandoned pending delivery replaced the live link")
	}
}

func TestProfileReleaseMarksUnavailable(t *testing.T) {
	m := &Manager{
		links:     make(map[string]*Link),
		pending:   make(map[string]chan *Link),
		available: true,
		done:      make(chan struct{}),
	}
	p := &profile{manager: m}
	p.Release()
	if m.Available() {
		t.Fatal("manager still reports available after profile release")
	}
}

func TestAcquireConnectLockRemovesIdleEntry(t *testing.T) {
	m := &Manager{connectLocks: make(map[string]*connectLockEntry)}
	const address = "AA:BB:CC:DD:EE:FF"

	release := m.acquireConnectLock(address)
	if got := len(m.connectLocks); got != 1 {
		t.Fatalf("connectLocks length while held = %d, want 1", got)
	}
	release()
	if got := len(m.connectLocks); got != 0 {
		t.Fatalf("connectLocks length after release = %d, want 0", got)
	}
}

func TestAcquireConnectLockSerializesWaiters(t *testing.T) {
	m := &Manager{connectLocks: make(map[string]*connectLockEntry)}
	const address = "AA:BB:CC:DD:EE:FF"

	releaseFirst := m.acquireConnectLock(address)
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		close(started)
		release := m.acquireConnectLock(address)
		release()
		close(done)
	}()
	<-started

	select {
	case <-done:
		t.Fatal("second caller acquired the lock while the first held it")
	case <-time.After(20 * time.Millisecond):
	}

	releaseFirst()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("second caller did not acquire after the first released")
	}
	if got := len(m.connectLocks); got != 0 {
		t.Fatalf("connectLocks length after both callers finished = %d, want 0", got)
	}
}
