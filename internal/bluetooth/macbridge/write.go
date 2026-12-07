package macbridge

import (
	"fmt"
	"net"
	"os"
	"sync"
	"time"
)

// writeResult reports one asynchronous channel-write completion. err is set
// for local shutdown; status carries the IOBluetooth IOReturn otherwise.
type writeResult struct {
	status int32
	err    error
}

type writeRequest struct {
	data []byte
	done chan writeResult
}

func newWriteRequest(p []byte) *writeRequest {
	return &writeRequest{
		data: append([]byte(nil), p...),
		done: make(chan writeResult, 1),
	}
}

// writeRegistry tracks asynchronous writes by refcon. Active entries are
// removed on completion, timeout, or close; a timed-out entry retires its
// buffer until the radio completes or the bridge stops so a late native write
// never reads reclaimed memory.
type writeRegistry struct {
	mu      sync.Mutex
	entries map[uint64]*writeRequest
	retired map[uint64]*writeRequest
	seq     uint64
	closed  bool
}

func newWriteRegistry() *writeRegistry {
	return &writeRegistry{
		entries: make(map[uint64]*writeRequest),
		retired: make(map[uint64]*writeRequest),
	}
}

func (r *writeRegistry) add(req *writeRequest) (uint64, bool) {
	if req == nil {
		return 0, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, false
	}
	r.seq++
	r.entries[r.seq] = req
	return r.seq, true
}

// complete delivers the status of an asynchronous write. A missing entry means
// the waiter already timed out and retired the request; the completion then
// just releases the retired buffer.
func (r *writeRegistry) complete(id uint64, status int32) bool {
	r.mu.Lock()
	req := r.entries[id]
	if req == nil {
		req = r.retired[id]
		delete(r.retired, id)
		r.mu.Unlock()
		return req != nil
	}
	delete(r.entries, id)
	r.mu.Unlock()
	req.done <- writeResult{status: status}
	return true
}

func (r *writeRegistry) discard(id uint64) {
	r.mu.Lock()
	delete(r.entries, id)
	r.mu.Unlock()
}

// retire removes a request whose waiter timed out but keeps its buffer alive
// until the radio completes or the bridge closes. IOBluetooth's asynchronous
// write path may still reference the bytes after the call returns.
func (r *writeRegistry) retire(id uint64) {
	r.mu.Lock()
	if req := r.entries[id]; req != nil {
		delete(r.entries, id)
		r.retired[id] = req
	}
	r.mu.Unlock()
}

// fail completes one request with a local shutdown error.
func (r *writeRegistry) fail(id uint64, err error) {
	if err == nil {
		err = net.ErrClosed
	}
	r.mu.Lock()
	req := r.entries[id]
	delete(r.entries, id)
	delete(r.retired, id)
	r.mu.Unlock()
	if req != nil {
		req.done <- writeResult{err: err}
	}
}

// close fails every pending request and rejects new ones. Callers blocked in
// WriteChunk wake through their done channels even if the run loop is gone.
// The buffers move to the retired set until dropRetired, because the radio may
// still reference bytes from a submission that was already in flight.
func (r *writeRegistry) close(err error) {
	if err == nil {
		err = net.ErrClosed
	}
	r.mu.Lock()
	requests := r.entries
	r.entries = make(map[uint64]*writeRequest)
	for id, req := range requests {
		r.retired[id] = req
	}
	r.closed = true
	r.mu.Unlock()
	for _, req := range requests {
		select {
		case req.done <- writeResult{err: err}:
		default:
		}
	}
}

// dropRetired releases buffers kept only for a possibly in-flight radio write.
// It is safe once the run loop has stopped.
func (r *writeRegistry) dropRetired() {
	r.mu.Lock()
	r.retired = make(map[uint64]*writeRequest)
	r.mu.Unlock()
}

func (r *writeRegistry) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// awaitWrite waits for an asynchronous write result, connection close, or the
// deadline. A deadline is mandatory at this layer: the caller supplies a
// bounded fallback so a missing radio callback cannot pin the mux writer.
func awaitWrite(req *writeRequest, done <-chan struct{}, deadline time.Time) error {
	if deadline.IsZero() {
		select {
		case result := <-req.done:
			return writeResultError(result)
		case <-done:
			return net.ErrClosed
		}
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return os.ErrDeadlineExceeded
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case result := <-req.done:
		return writeResultError(result)
	case <-done:
		return net.ErrClosed
	case <-timer.C:
		return os.ErrDeadlineExceeded
	}
}

func writeResultError(result writeResult) error {
	if result.err != nil {
		return result.err
	}
	if result.status != 0 {
		return fmt.Errorf("macbridge: RFCOMM write status %d", result.status)
	}
	return nil
}
