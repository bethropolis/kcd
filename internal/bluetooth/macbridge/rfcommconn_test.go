package macbridge

import (
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

type fakeChannel struct {
	mtu int

	mu         sync.Mutex
	writes     [][]byte
	writeFn    func(p []byte, done <-chan struct{}, deadline time.Time) (int, error)
	closeCount int
	closed     chan struct{}
	closeOnce  sync.Once
}

func newFakeChannel(mtu int) *fakeChannel {
	return &fakeChannel{mtu: mtu, closed: make(chan struct{})}
}

func (f *fakeChannel) WriteChunk(p []byte, done <-chan struct{}, deadline time.Time) (int, error) {
	if f.writeFn != nil {
		return f.writeFn(p, done, deadline)
	}
	f.mu.Lock()
	f.writes = append(f.writes, append([]byte(nil), p...))
	f.mu.Unlock()
	return len(p), nil
}

func (f *fakeChannel) CloseChannel() error {
	f.closeOnce.Do(func() {
		f.mu.Lock()
		f.closeCount++
		f.mu.Unlock()
		close(f.closed)
	})
	return nil
}

func (f *fakeChannel) MTU() int { return f.mtu }

func (f *fakeChannel) recorded() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]byte, len(f.writes))
	copy(out, f.writes)
	return out
}

func (f *fakeChannel) closes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closeCount
}

func newTestConn(t *testing.T, ch Channel, mtu int) *RFCOMMConn {
	t.Helper()
	conn, err := NewRFCOMMConn(ch, mtu, "AA:BB:CC:DD:EE:FF")
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestRFCOMMConnReadPartial(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	if err := conn.Push([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	n, err := conn.Read(buf)
	if err != nil || n != 2 || string(buf[:n]) != "he" {
		t.Fatalf("first read = %d %q %v", n, buf[:n], err)
	}
	buf = make([]byte, 8)
	n, err = conn.Read(buf)
	if err != nil || n != 3 || string(buf[:n]) != "llo" {
		t.Fatalf("second read = %d %q %v", n, buf[:n], err)
	}
	conn.Fail(io.EOF)
	if _, err := conn.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("read after EOF = %v, want io.EOF", err)
	}
}

func TestRFCOMMConnReadQueuedThenRemoteEOF(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	if err := conn.Push([]byte("tail")); err != nil {
		t.Fatal(err)
	}
	conn.Fail(io.EOF)
	buf := make([]byte, 16)
	n, err := conn.Read(buf)
	if err != nil || string(buf[:n]) != "tail" {
		t.Fatalf("draining read = %d %q %v", n, buf[:n], err)
	}
	if _, err := conn.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("read after drained EOF = %v, want io.EOF", err)
	}
}

func TestRFCOMMConnLocalCloseDiscardsQueue(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	if err := conn.Push([]byte("ignored")); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 16)); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("read after close = %v, want net.ErrClosed", err)
	}
	select {
	case <-ch.closed:
	case <-time.After(time.Second):
		t.Fatal("channel was not closed")
	}
}

func TestRFCOMMConnOverflowCloses(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	chunk := make([]byte, maxCallbackChunk)
	for i := 0; i < inboundCap/maxCallbackChunk; i++ {
		if err := conn.Push(chunk); err != nil {
			t.Fatalf("push %d: %v", i, err)
		}
	}
	if err := conn.Push([]byte{1}); !errors.Is(err, ErrQueueOverflow) {
		t.Fatalf("overflow push = %v, want ErrQueueOverflow", err)
	}
	if _, err := conn.Read(make([]byte, 16)); !errors.Is(err, ErrQueueOverflow) {
		t.Fatalf("read after overflow = %v, want ErrQueueOverflow", err)
	}
	select {
	case <-ch.closed:
	case <-time.After(time.Second):
		t.Fatal("overflow did not close the channel")
	}
}

func TestRFCOMMConnOversizedCallbackCloses(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	if err := conn.Push(make([]byte, maxCallbackChunk+1)); !errors.Is(err, ErrQueueOverflow) {
		t.Fatalf("oversized push = %v, want ErrQueueOverflow", err)
	}
}

func TestRFCOMMConnZeroLengthIgnored(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	if err := conn.Push(nil); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if _, err := conn.Read(make([]byte, 4)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read = %v, want deadline exceeded", err)
	}
}

func TestRFCOMMConnPartialWrite(t *testing.T) {
	ch := newFakeChannel(990)
	var order []byte
	ch.writeFn = func(p []byte, _ <-chan struct{}, _ time.Time) (int, error) {
		half := len(p) / 2
		if half == 0 {
			half = len(p)
		}
		order = append(order, p[:half]...)
		return half, nil
	}
	conn := newTestConn(t, ch, 990)
	payload := []byte("abcdefghij")
	n, err := conn.Write(payload)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(payload) {
		t.Fatalf("write = %d, want %d", n, len(payload))
	}
	if string(order) != string(payload) {
		t.Fatalf("write order = %q, want %q", order, payload)
	}
}

func TestRFCOMMConnZeroProgressWrite(t *testing.T) {
	ch := newFakeChannel(990)
	ch.writeFn = func([]byte, <-chan struct{}, time.Time) (int, error) { return 0, nil }
	conn := newTestConn(t, ch, 990)
	if _, err := conn.Write([]byte("x")); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("write = %v, want io.ErrShortWrite", err)
	}
}

func TestRFCOMMConnWriteErrorMidStream(t *testing.T) {
	ch := newFakeChannel(4)
	calls := 0
	ch.writeFn = func(p []byte, _ <-chan struct{}, _ time.Time) (int, error) {
		calls++
		if calls == 2 {
			return 0, errors.New("radio failed")
		}
		return len(p), nil
	}
	conn := newTestConn(t, ch, 4)
	n, err := conn.Write([]byte("abcdefgh"))
	if err == nil {
		t.Fatal("write did not fail")
	}
	if n != 4 {
		t.Fatalf("partial write = %d, want 4", n)
	}
	if _, err := conn.Write([]byte("x")); err == nil {
		t.Fatal("write after failure succeeded, want a closed error")
	}
}

func TestRFCOMMConnMTUChunking(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	payload := make([]byte, 4096)
	for i := range payload {
		payload[i] = byte(i)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	chunks := ch.recorded()
	want := []int{990, 990, 990, 990, 136}
	if len(chunks) != len(want) {
		t.Fatalf("chunks = %d, want %d", len(chunks), len(want))
	}
	var joined []byte
	for i, chunk := range chunks {
		if len(chunk) != want[i] {
			t.Fatalf("chunk %d length = %d, want %d", i, len(chunk), want[i])
		}
		joined = append(joined, chunk...)
	}
	if string(joined) != string(payload) {
		t.Fatal("chunked write did not preserve byte order")
	}
}

func TestRFCOMMConnBadMTU(t *testing.T) {
	ch := newFakeChannel(0)
	if _, err := NewRFCOMMConn(ch, 0, "AA:BB:CC:DD:EE:FF"); err == nil {
		t.Fatal("zero MTU was accepted")
	}
	huge := newTestConn(t, newFakeChannel(200000), 200000)
	if huge.MTU() != maxWriteChunk {
		t.Fatalf("MTU = %d, want clamp to %d", huge.MTU(), maxWriteChunk)
	}
	chunks := newFakeChannel(200000)
	conn := newTestConn(t, chunks, 200000)
	if _, err := conn.Write(make([]byte, 70000)); err != nil {
		t.Fatal(err)
	}
	for _, chunk := range chunks.recorded() {
		if len(chunk) > maxWriteChunk {
			t.Fatalf("chunk length = %d exceeds %d", len(chunk), maxWriteChunk)
		}
	}
}

func TestRFCOMMConnCloseDuringRead(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	result := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 4))
		result <- err
	}()
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("read = %v, want net.ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked read did not wake on close")
	}
}

func TestRFCOMMConnCloseDuringWrite(t *testing.T) {
	ch := newFakeChannel(990)
	started := make(chan struct{})
	ch.writeFn = func(_ []byte, done <-chan struct{}, _ time.Time) (int, error) {
		close(started)
		<-done
		return 0, net.ErrClosed
	}
	conn := newTestConn(t, ch, 990)
	result := make(chan error, 1)
	go func() {
		_, err := conn.Write([]byte("blocked"))
		result <- err
	}()
	<-started
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("write = %v, want net.ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked write did not wake on close")
	}
}

func TestRFCOMMConnReadDeadline(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if _, err := conn.Read(make([]byte, 4)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read = %v, want deadline exceeded", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	if err := conn.Push([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	if n, err := conn.Read(buf); err != nil || string(buf[:n]) != "ok" {
		t.Fatalf("read after clearing deadline = %d %q %v", n, buf[:n], err)
	}
}

func TestRFCOMMConnWriteDeadline(t *testing.T) {
	ch := newFakeChannel(990)
	ch.writeFn = func(_ []byte, _ <-chan struct{}, deadline time.Time) (int, error) {
		if deadline.IsZero() {
			return 0, errors.New("missing deadline")
		}
		if wait := time.Until(deadline); wait > 0 {
			time.Sleep(wait)
		}
		return 0, os.ErrDeadlineExceeded
	}
	conn := newTestConn(t, ch, 990)
	_ = conn.SetWriteDeadline(time.Now().Add(20 * time.Millisecond))
	n, err := conn.Write([]byte("blocked"))
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("write = %v, want deadline exceeded", err)
	}
	if n != 0 {
		t.Fatalf("partial write = %d, want 0", n)
	}
}

func TestRFCOMMConnDoubleClose(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	conn.Fail(io.EOF)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch.closed:
	case <-time.After(time.Second):
		t.Fatal("channel close was not requested")
	}
	if got := ch.closes(); got != 1 {
		t.Fatalf("close count = %d, want 1", got)
	}
}

func TestRFCOMMConnAddresses(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	if conn.Network() != "bluetooth" {
		t.Fatalf("network = %q", conn.Network())
	}
	if conn.RemoteAddr() == nil || conn.RemoteAddr().String() != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("remote addr = %v", conn.RemoteAddr())
	}
	if conn.LocalAddr() == nil {
		t.Fatal("local addr is nil")
	}
}

func TestRFCOMMConnRingWrap(t *testing.T) {
	ch := newFakeChannel(990)
	conn := &RFCOMMConn{
		address: "AA:BB:CC:DD:EE:FF",
		ch:      ch,
		mtu:     990,
		buf:     make([]byte, 8),
		notify:  make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	if err := conn.Push([]byte("abcdef")); err != nil {
		t.Fatal(err)
	}
	first := make([]byte, 4)
	if n, err := conn.Read(first); err != nil || string(first[:n]) != "abcd" {
		t.Fatalf("first read = %q %v", first[:n], err)
	}
	conn.mu.Lock()
	if conn.head != 4 || conn.size != 2 {
		t.Fatalf("ring state head=%d size=%d, want head=4 size=2", conn.head, conn.size)
	}
	conn.mu.Unlock()
	if err := conn.Push([]byte("ghijk")); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 7)
	if _, err := io.ReadFull(conn, out); err != nil || string(out) != "efghijk" {
		t.Fatalf("wrapped read = %q %v", out, err)
	}
}

func TestRFCOMMConnPushAfterClose(t *testing.T) {
	ch := newFakeChannel(990)
	conn := newTestConn(t, ch, 990)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := conn.Push([]byte("late")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("push after close = %v, want net.ErrClosed", err)
	}
}
