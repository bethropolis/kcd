package macbridge

import (
	"fmt"
	"sync"
)

// earlyData keeps bytes that arrive before the RFCOMM connection installs its
// callback sink. Each channel has a fixed bound so a peer cannot grow memory
// use without limit.
type earlyData struct {
	mu    sync.Mutex
	limit int
	buf   map[uintptr][]byte
}

func newEarlyData(limit int) *earlyData {
	if limit <= 0 {
		limit = 64 << 10
	}
	return &earlyData{limit: limit, buf: make(map[uintptr][]byte)}
}

func (e *earlyData) Add(id uintptr, p []byte) error {
	if e == nil {
		return ErrBridgeClosed
	}
	if len(p) == 0 {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	existing := e.buf[id]
	if len(existing)+len(p) > e.limit {
		return fmt.Errorf("%w: early data for channel %#x exceeds %d bytes", ErrQueueOverflow, id, e.limit)
	}
	e.buf[id] = append(existing, p...)
	return nil
}

func (e *earlyData) Take(id uintptr) []byte {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.buf[id]
	delete(e.buf, id)
	return p
}

func (e *earlyData) Drop(id uintptr) {
	if e == nil {
		return
	}
	e.mu.Lock()
	delete(e.buf, id)
	e.mu.Unlock()
}

func (e *earlyData) Len(id uintptr) int {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.buf[id])
}
