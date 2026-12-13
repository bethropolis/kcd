package macbridge

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

// trackingConn is a net.Conn whose Close is observable without a peer.
type trackingConn struct {
	mu     sync.Mutex
	closed bool
}

func (c *trackingConn) Read([]byte) (int, error) { return 0, net.ErrClosed }
func (c *trackingConn) Write(p []byte) (int, error) {
	return len(p), nil
}
func (c *trackingConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}
func (c *trackingConn) LocalAddr() net.Addr              { return Addr{} }
func (c *trackingConn) RemoteAddr() net.Addr             { return Addr{} }
func (c *trackingConn) SetDeadline(time.Time) error      { return nil }
func (c *trackingConn) SetReadDeadline(time.Time) error  { return nil }
func (c *trackingConn) SetWriteDeadline(time.Time) error { return nil }
func (c *trackingConn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func TestDialStateFinishIsExactlyOnce(t *testing.T) {
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")
	first := &trackingConn{}
	second := &trackingConn{}
	dial.finish(first, nil)
	dial.finish(second, nil)

	result, ok := dial.take()
	if !ok || result.conn != first {
		t.Fatalf("take = %v, %v; want first connection", result.conn, ok)
	}
	if !second.isClosed() {
		t.Fatal("late finish did not close its connection")
	}
	if _, ok := dial.take(); ok {
		t.Fatal("second take succeeded")
	}
}

func TestDialStateAbandonTakesCompletedConn(t *testing.T) {
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")
	conn := &trackingConn{}
	dial.finish(conn, nil)

	stolen, ok := dial.abandon()
	if !ok || stolen != conn {
		t.Fatalf("abandon = %v, %v; want completed connection", stolen, ok)
	}
	if _, ok := dial.take(); ok {
		t.Fatal("take returned a connection after abandon")
	}
	if _, ok := dial.abandon(); ok {
		t.Fatal("second abandon won the race")
	}
}

func TestDialStateFinishAfterAbandonCloses(t *testing.T) {
	dial := newDialState(context.Background(), "AA:BB:CC:DD:EE:FF")
	if _, ok := dial.abandon(); !ok {
		t.Fatal("abandon did not win")
	}
	conn := &trackingConn{}
	dial.finish(conn, nil)
	if !conn.isClosed() {
		t.Fatal("finish after abandon did not close the connection")
	}
}

func TestAwaitDialCancelWhileInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	dial := newDialState(ctx, "AA:BB:CC:DD:EE:FF")
	loopDone := make(chan struct{})
	abandoned := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		conn, err := awaitDial(ctx, loopDone, dial, func() {
			if stolen, ok := dial.abandon(); ok && stolen != nil {
				_ = stolen.Close()
			}
			close(abandoned)
		})
		if conn != nil {
			t.Errorf("awaitDial returned a connection on cancel")
		}
		result <- err
	}()
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("awaitDial = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("awaitDial did not return on cancellation")
	}
	select {
	case <-abandoned:
	case <-time.After(time.Second):
		t.Fatal("awaitDial did not abandon the dial")
	}
	// A completion that arrives after cancellation must be closed, not leaked.
	late := &trackingConn{}
	dial.finish(late, nil)
	if !late.isClosed() {
		t.Fatal("late completion was not closed")
	}
}

func TestAwaitDialLoopCloseDrainsResult(t *testing.T) {
	ctx := context.Background()
	dial := newDialState(ctx, "AA:BB:CC:DD:EE:FF")
	loopDone := make(chan struct{})
	close(loopDone)
	result := make(chan error, 1)
	go func() {
		conn, err := awaitDial(ctx, loopDone, dial, func() {
			if stolen, ok := dial.abandon(); ok && stolen != nil {
				_ = stolen.Close()
			}
		})
		if conn != nil {
			_ = conn.Close()
		}
		result <- err
	}()
	select {
	case err := <-result:
		if !errors.Is(err, ErrBridgeClosed) {
			t.Fatalf("awaitDial = %v, want ErrBridgeClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("awaitDial did not return on loop shutdown")
	}
	late := &trackingConn{}
	dial.finish(late, nil)
	if !late.isClosed() {
		t.Fatal("completion after loop close was not closed")
	}
}

func TestAwaitDialCompletedResult(t *testing.T) {
	ctx := context.Background()
	dial := newDialState(ctx, "AA:BB:CC:DD:EE:FF")
	conn := &trackingConn{}
	dial.finish(conn, nil)
	got, err := awaitDial(ctx, make(chan struct{}), dial, func() { t.Fatal("abandon called") })
	if err != nil || got != conn {
		t.Fatalf("awaitDial = %v, %v; want the completed connection", got, err)
	}
}

func TestAwaitDialCompletedThenCanceledCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	dial := newDialState(ctx, "AA:BB:CC:DD:EE:FF")
	conn := &trackingConn{}
	dial.finish(conn, nil)
	cancel()
	got, err := awaitDial(ctx, make(chan struct{}), dial, func() {
		if stolen, ok := dial.abandon(); ok && stolen != nil {
			_ = stolen.Close()
		}
	})
	if got != nil {
		t.Fatal("awaitDial returned a connection for a canceled caller")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("awaitDial = %v, want context.Canceled", err)
	}
	if !conn.isClosed() {
		t.Fatal("connection completed before cancellation was not closed")
	}
}

func TestDialStateResourceOwnership(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	dial := newDialState(ctx, "11:22:33:44:55:66")
	if dial.isAbandoned() {
		t.Fatal("new dial is abandoned")
	}
	if err := dial.contextErr(); err != nil {
		t.Fatalf("contextErr = %v, want nil", err)
	}
	if !dial.setDevice(7) {
		t.Fatal("setDevice rejected a live dial")
	}
	if got := dial.takeDevice(); got != 7 {
		t.Fatalf("takeDevice = %d, want 7", got)
	}
	dial.setChannel(9)
	if got := dial.takeChannel(); got != 9 {
		t.Fatalf("takeChannel = %d, want 9", got)
	}
	cancel()
	if err := dial.contextErr(); !errors.Is(err, context.Canceled) {
		t.Fatalf("contextErr after cancel = %v, want context.Canceled", err)
	}
	if _, ok := dial.abandon(); !ok {
		t.Fatal("abandon did not win")
	}
	if !dial.isAbandoned() {
		t.Fatal("abandon left the dial live")
	}
	if dial.setDevice(1) {
		t.Fatal("setDevice accepted an abandoned dial")
	}
}

func TestAwaitDialError(t *testing.T) {
	ctx := context.Background()
	dial := newDialState(ctx, "22:33:44:55:66:77")
	boom := errors.New("radio failed")
	dial.finish(nil, boom)
	if _, err := awaitDial(ctx, make(chan struct{}), dial, nil); !errors.Is(err, boom) {
		t.Fatalf("awaitDial = %v, want %v", err, boom)
	}
}

func TestDialGateHonorsContextWhileHeld(t *testing.T) {
	gate := newDialGate()
	if err := gate.acquire(context.Background(), make(chan struct{})); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := gate.acquire(ctx, make(chan struct{}))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second acquire = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("second acquire blocked for %v", elapsed)
	}
	gate.release()
	if err := gate.acquire(context.Background(), make(chan struct{})); err != nil {
		t.Fatalf("acquire after release = %v", err)
	}
	gate.release()
}

func TestDialGateUnblocksOnLoopClose(t *testing.T) {
	gate := newDialGate()
	if err := gate.acquire(context.Background(), make(chan struct{})); err != nil {
		t.Fatal(err)
	}
	loopDone := make(chan struct{})
	close(loopDone)
	if err := gate.acquire(context.Background(), loopDone); !errors.Is(err, ErrBridgeClosed) {
		t.Fatalf("acquire after loop close = %v, want ErrBridgeClosed", err)
	}
	gate.release()
}
