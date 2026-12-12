package bluetooth

import (
	"net"
	"sync"
	"testing"
	"time"
)

type closeSignalConn struct {
	net.Conn
	closed chan struct{}
	once   sync.Once
}

func (c *closeSignalConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func TestDeliverConnDemotesOutboundWhenDialOwnsAddress(t *testing.T) {
	m := newTestManager(&fakeRegistrar{})
	defer m.Close()

	const address = "AA:BB:CC:DD:EE:FF"
	wait := make(chan *Link, 1)
	m.pending[address] = wait

	left, right := net.Pipe()
	defer right.Close()
	go m.deliverConn(address, left, true)

	select {
	case link := <-wait:
		if link == nil {
			t.Fatal("pending dial received nil")
		}
		if link.Incoming {
			t.Fatal("link delivered to a dial was marked inbound")
		}
		_ = link.Close()
	case <-time.After(time.Second):
		t.Fatal("pending dial did not receive the link")
	}
}

func TestDeliverConnAbandonedDrainDoesNotInstallLink(t *testing.T) {
	m := newTestManager(&fakeRegistrar{})
	defer m.Close()

	const address = "AA:BB:CC:DD:EE:FF"
	wait := make(chan *Link, 1)
	m.abandoned[address] = wait

	left, right := net.Pipe()
	defer right.Close()
	go m.deliverConn(address, left, true)

	select {
	case link := <-wait:
		if link == nil {
			t.Fatal("abandoned drain received nil")
		}
		m.mu.Lock()
		installed := m.links[address]
		m.mu.Unlock()
		if installed != nil {
			t.Fatal("abandoned delivery installed a live link")
		}
		_ = link.Close()
	case <-time.After(time.Second):
		t.Fatal("abandoned drain did not receive the link")
	}
}

func TestDeliverConnClosedManagerClosesRaw(t *testing.T) {
	m := newTestManager(&fakeRegistrar{})
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()

	left, right := net.Pipe()
	defer right.Close()
	m.deliverConn("AA:BB:CC:DD:EE:FF", left, true)

	_ = right.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := right.Read(make([]byte, 1)); err == nil {
		t.Fatal("raw connection was not closed by a closed manager")
	}
}

func TestManagerCloseSettlesBeforeClosingLinks(t *testing.T) {
	m := newTestManager(&fakeRegistrar{})
	m.closeSettle = 300 * time.Millisecond

	left, right := net.Pipe()
	defer right.Close()
	raw := &closeSignalConn{Conn: left, closed: make(chan struct{})}
	m.links["AA:BB:CC:DD:EE:FF"] = &Link{Conn: raw}

	started := time.Now()
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(started); elapsed < m.closeSettle {
		t.Fatalf("Close returned after %s, want at least the %s settle", elapsed, m.closeSettle)
	}
	select {
	case <-raw.closed:
	default:
		t.Fatal("link was not closed by Close")
	}
}

func TestDeliverConnCloseDuringSettleClosesRaw(t *testing.T) {
	m := newTestManager(&fakeRegistrar{})
	m.settle = time.Hour

	left, right := net.Pipe()
	defer right.Close()
	raw := &closeSignalConn{Conn: left, closed: make(chan struct{})}

	go m.deliverConn("AA:BB:CC:DD:EE:FF", raw, true)
	_ = m.Close()

	select {
	case <-raw.closed:
	case <-time.After(time.Second):
		t.Fatal("raw connection was not closed when the manager closed during settle")
	}
}
