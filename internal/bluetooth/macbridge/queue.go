package macbridge

import (
	"context"
	"sync"
)

// jobQueue is a bounded FIFO of functions executed on one owner goroutine.
// Posting never runs the job inline, so a caller cannot deadlock on the owner.
type jobQueue struct {
	mu        sync.Mutex
	jobs      []func()
	scheduled bool
	closed    bool
	max       int
	closedCh  chan struct{}
	wake      func() error
}

func newJobQueue(max int, wake func() error) *jobQueue {
	if max <= 0 {
		max = 64
	}
	return &jobQueue{
		max:      max,
		closedCh: make(chan struct{}),
		wake:     wake,
	}
}

// post enqueues fn and asks the owner to drain. It returns ErrBridgeClosed
// after close and ErrQueueOverflow when the bound is reached.
func (q *jobQueue) post(fn func()) error {
	if fn == nil {
		return nil
	}
	wake := false
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return ErrBridgeClosed
	}
	if len(q.jobs) >= q.max {
		q.mu.Unlock()
		return ErrQueueOverflow
	}
	q.jobs = append(q.jobs, fn)
	if !q.scheduled {
		q.scheduled = true
		wake = true
	}
	q.mu.Unlock()
	if wake && q.wake != nil {
		return q.wake()
	}
	return nil
}

// postWait enqueues fn and waits for it to finish. A canceled wait does not
// cancel the queued job; the job must be idempotent and check its own state.
func (q *jobQueue) postWait(ctx context.Context, fn func()) error {
	done := make(chan struct{})
	if err := q.post(func() {
		defer close(done)
		fn()
	}); err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-q.closedCh:
		return ErrBridgeClosed
	}
}

// drain runs every queued job in FIFO order. Jobs added during the drain are
// picked up by the same drain instead of scheduling a second one.
func (q *jobQueue) drain() {
	for {
		q.mu.Lock()
		jobs := q.jobs
		q.jobs = nil
		if len(jobs) == 0 {
			q.scheduled = false
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()

		for _, fn := range jobs {
			q.mu.Lock()
			closed := q.closed
			q.mu.Unlock()
			if closed {
				return
			}
			fn()
		}
	}
}

// close rejects new work and unblocks postWait callers. It is idempotent.
func (q *jobQueue) close() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.closed = true
	q.jobs = nil
	q.scheduled = false
	close(q.closedCh)
	q.mu.Unlock()
}

// callbackTable maps an opaque channel identity to the sink that receives
// copied data. Closing the table makes later callbacks harmless no-ops.
type callbackTable struct {
	mu      sync.Mutex
	entries map[uintptr]func([]byte)
	closed  bool
}

func newCallbackTable() *callbackTable {
	return &callbackTable{entries: make(map[uintptr]func([]byte))}
}

func (t *callbackTable) register(id uintptr, fn func([]byte)) error {
	if id == 0 || fn == nil {
		return ErrCallbackUnavailable
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return ErrBridgeClosed
	}
	t.entries[id] = fn
	return nil
}

func (t *callbackTable) unregister(id uintptr) {
	t.mu.Lock()
	delete(t.entries, id)
	t.mu.Unlock()
}

// dispatch copies data before calling the sink. The Objective-C buffer is only
// valid for the duration of the callback, so nothing may retain it.
func (t *callbackTable) dispatch(id uintptr, data []byte) bool {
	t.mu.Lock()
	fn := t.entries[id]
	closed := t.closed
	t.mu.Unlock()
	if closed || fn == nil {
		return false
	}
	if len(data) == 0 {
		return true
	}
	copied := append([]byte(nil), data...)
	fn(copied)
	return true
}

func (t *callbackTable) close() {
	t.mu.Lock()
	t.closed = true
	t.entries = make(map[uintptr]func([]byte))
	t.mu.Unlock()
}

// Lifecycle tracks start/stop state so repeated calls stay idempotent.
type Lifecycle struct {
	mu      sync.Mutex
	started bool
	stopped bool
}

// Start marks the component running. It fails once the component is stopped.
func (l *Lifecycle) Start() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return ErrBridgeClosed
	}
	l.started = true
	return nil
}

// Stop marks the component stopped; later Start calls fail.
func (l *Lifecycle) Stop() {
	l.mu.Lock()
	l.stopped = true
	l.mu.Unlock()
}

// Running reports whether Start was called and Stop was not.
func (l *Lifecycle) Running() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.started && !l.stopped
}

// Closed reports whether Stop was called.
func (l *Lifecycle) Closed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stopped
}
