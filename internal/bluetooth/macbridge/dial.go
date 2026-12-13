package macbridge

import (
	"context"
	"net"
	"sync"
	"time"
)

// dialResult is published exactly once by a dial attempt. Ownership of conn
// transfers to whoever claims the result.
type dialResult struct {
	conn net.Conn
	err  error
}

// dialState carries one outgoing attempt from Dial to the Objective-C run loop.
// finish and abandon resolve the same state under mu so a completed connection
// is either claimed by Dial or closed by cancellation, never both and never
// neither.
type dialState struct {
	canonical string
	ctx       context.Context
	done      chan struct{}
	started   time.Time

	mu        sync.Mutex
	result    dialResult
	finished  bool
	claimed   bool
	abandoned bool
	device    uintptr
	channel   uintptr
}

func newDialState(ctx context.Context, canonical string) *dialState {
	return &dialState{
		canonical: canonical,
		ctx:       ctx,
		done:      make(chan struct{}),
		started:   time.Now(),
	}
}

// finish publishes the attempt outcome. A late result after cancellation or
// after Dial claimed another result has no receiver, so its connection is
// closed here.
func (d *dialState) finish(conn net.Conn, err error) {
	d.mu.Lock()
	if d.finished || d.claimed || d.abandoned {
		d.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
		return
	}
	d.finished = true
	d.result = dialResult{conn: conn, err: err}
	close(d.done)
	d.mu.Unlock()
}

// take claims a completed result. It fails after cancellation so the caller
// cannot return a connection that abandon already took responsibility for.
func (d *dialState) take() (dialResult, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.finished || d.claimed || d.abandoned {
		return dialResult{}, false
	}
	d.claimed = true
	result := d.result
	d.result = dialResult{}
	return result, true
}

// abandon cancels the attempt and returns any already-published connection so
// the caller can close it. The second result reports whether this call won the
// race; a false value means another owner already claimed the dial.
func (d *dialState) abandon() (net.Conn, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.abandoned || d.claimed {
		return nil, false
	}
	d.abandoned = true
	if !d.finished {
		// Wake a dial still waiting in awaitDial; finish after this point only
		// has a connection to close, never a result to publish.
		close(d.done)
		return nil, true
	}
	conn := d.result.conn
	d.result = dialResult{}
	return conn, true
}

func (d *dialState) isAbandoned() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.abandoned
}

// contextErr reports why the caller stopped waiting, if it did. The run loop
// checks this between steps so a canceled dial never starts new SDP or RFCOMM
// work.
func (d *dialState) contextErr() error {
	if d.ctx == nil {
		return nil
	}
	return d.ctx.Err()
}

func (d *dialState) setDevice(id uintptr) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.abandoned || d.finished {
		return false
	}
	d.device = id
	return true
}

func (d *dialState) takeDevice() uintptr {
	d.mu.Lock()
	defer d.mu.Unlock()
	id := d.device
	d.device = 0
	return id
}

func (d *dialState) setChannel(id uintptr) {
	d.mu.Lock()
	d.channel = id
	d.mu.Unlock()
}

func (d *dialState) takeChannel() uintptr {
	d.mu.Lock()
	defer d.mu.Unlock()
	id := d.channel
	d.channel = 0
	return id
}

// channelID reports the channel associated with this open attempt. It is used
// to route data that arrives before the connection callback sink is installed.
func (d *dialState) channelID() uintptr {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.channel
}

// awaitDial waits for completion, caller cancellation, or bridge shutdown. The
// abandon callback must atomically cancel the dial and close any connection it
// already produced, covering both cancellation paths.
func awaitDial(ctx context.Context, loopDone <-chan struct{}, dial *dialState, abandon func()) (net.Conn, error) {
	select {
	case <-dial.done:
		result, ok := dial.take()
		if !ok {
			// Cancellation won the race after the done channel closed.
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, ErrBridgeClosed
		}
		if result.err != nil {
			return nil, result.err
		}
		if err := ctx.Err(); err != nil {
			if result.conn != nil {
				_ = result.conn.Close()
			}
			return nil, err
		}
		return result.conn, nil
	case <-ctx.Done():
		if abandon != nil {
			abandon()
		}
		return nil, ctx.Err()
	case <-loopDone:
		if abandon != nil {
			abandon()
		}
		return nil, ErrBridgeClosed
	}
}

// dialGate serializes outgoing SDP/RFCOMM opens without making a waiting dial
// block past its own context. It holds one token; Close closes the run loop's
// Done channel, which wakes every waiter.
type dialGate struct {
	token chan struct{}
}

func newDialGate() *dialGate {
	gate := &dialGate{token: make(chan struct{}, 1)}
	gate.token <- struct{}{}
	return gate
}

func (g *dialGate) acquire(ctx context.Context, loopDone <-chan struct{}) error {
	select {
	case <-g.token:
	case <-ctx.Done():
		return ctx.Err()
	case <-loopDone:
		return ErrBridgeClosed
	}
	if err := ctx.Err(); err != nil {
		g.release()
		return err
	}
	select {
	case <-loopDone:
		g.release()
		return ErrBridgeClosed
	default:
	}
	return nil
}

func (g *dialGate) release() {
	select {
	case g.token <- struct{}{}:
	default:
	}
}
