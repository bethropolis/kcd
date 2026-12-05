package bluetooth

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

func newMuxPair(t *testing.T) (*Mux, *Mux) {
	t.Helper()
	left, right := net.Pipe()
	a := NewMux(left)
	b := NewMux(right)
	t.Cleanup(func() {
		_ = a.Close()
		_ = b.Close()
	})
	return a, b
}

func TestMuxDefaultChannelRoundTrip(t *testing.T) {
	a, b := newMuxPair(t)
	ca, cb := a.DefaultChannel(), b.DefaultChannel()
	if ca == nil || cb == nil {
		t.Fatal("default channel missing")
	}
	ca.SetWriteDeadline(time.Now().Add(2 * time.Second))
	cb.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := ca.Write([]byte("hello")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(cb, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "hello" {
		t.Fatalf("read %q, want hello", buf)
	}
}

func TestMuxOpenChannelRoundTripAndClose(t *testing.T) {
	a, b := newMuxPair(t)
	ca, err := a.OpenChannel()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cb, err := b.WaitChannel(ctx, ca.ID())
	if err != nil {
		t.Fatalf("wait channel: %v", err)
	}
	ca.SetWriteDeadline(time.Now().Add(2 * time.Second))
	cb.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := ca.Write([]byte("payload")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 7)
	if _, err := io.ReadFull(cb, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "payload" {
		t.Fatalf("read %q, want payload", buf)
	}
	if err := ca.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	cb.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := cb.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("read after close = %v, want EOF", err)
	}
}

func TestMuxRejectsOversizedCredit(t *testing.T) {
	m := &Mux{
		channels: make(map[ChannelID]*Channel),
		waiters:  make(map[ChannelID][]chan *Channel),
		writeCh:  make(chan *frameBuffer, 8),
		done:     make(chan struct{}),
		version:  true,
	}
	id, err := NewChannelID()
	if err != nil {
		t.Fatal(err)
	}
	ch := newChannel(m, id)
	m.channels[id] = ch
	if err := m.handleFrame(frameWrite, id, []byte("x")); err == nil {
		t.Fatal("expected WRITE without credit to fail")
	}
	if err := ch.addCredit(maxChannelCredit); err != nil {
		t.Fatalf("add credit: %v", err)
	}
	if err := ch.addCredit(1); err == nil {
		t.Fatal("expected credit overflow")
	}
}

func TestMuxRejectsBadVersionFrames(t *testing.T) {
	m := &Mux{
		channels: make(map[ChannelID]*Channel),
		waiters:  make(map[ChannelID][]chan *Channel),
		writeCh:  make(chan *frameBuffer, 8),
		done:     make(chan struct{}),
	}
	short := []byte{0, 1}
	if err := m.handleFrame(frameProtocolVersion, ChannelID{}, short); err == nil {
		t.Fatal("expected short version to fail")
	}
	unsupported := []byte{0, 2, 0, 3}
	if err := m.handleFrame(frameProtocolVersion, ChannelID{}, unsupported); err == nil {
		t.Fatal("expected unsupported version to fail")
	}
	if err := m.handleFrame(frameProtocolVersion, ChannelID{}, []byte{0, 1, 0, 1}); err != nil {
		t.Fatalf("valid version: %v", err)
	}
	if err := m.handleFrame(frameProtocolVersion, ChannelID{}, []byte{0, 1, 0, 1}); err == nil {
		t.Fatal("expected duplicate version to fail")
	}
}

func TestMuxRequiresVersionFirst(t *testing.T) {
	m := &Mux{
		channels: make(map[ChannelID]*Channel),
		waiters:  make(map[ChannelID][]chan *Channel),
		writeCh:  make(chan *frameBuffer, 8),
		done:     make(chan struct{}),
	}
	if err := m.handleFrame(frameOpenChannel, ChannelID{}, nil); err == nil {
		t.Fatal("expected non-version first frame to fail")
	}
}

func TestMuxSetOnClose(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	m := NewMux(left)
	var calls atomic.Int32
	m.SetOnClose(func() { calls.Add(1) })
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("onClose calls = %d, want 1", got)
	}
	// Registering after closure runs immediately, not on a second Close.
	m.SetOnClose(func() { calls.Add(1) })
	if got := calls.Load(); got != 2 {
		t.Fatalf("onClose calls after late registration = %d, want 2", got)
	}
}

func TestNormalizeAddress(t *testing.T) {
	got, err := NormalizeAddress("aa:bb:cc:dd:ee:ff")
	if err != nil {
		t.Fatal(err)
	}
	if got != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("normalized = %q", got)
	}
	if _, err := NormalizeAddress("not-a-mac"); err == nil {
		t.Fatal("expected invalid address to fail")
	}
}

func TestMuxWaitChannelClaimsEarlyClosed(t *testing.T) {
	m := &Mux{
		channels:  make(map[ChannelID]*Channel),
		waiters:   make(map[ChannelID][]chan *Channel),
		writeCh:   make(chan *frameBuffer, 8),
		controlCh: make(chan *frameBuffer, 8),
		done:      make(chan struct{}),
		version:   true,
	}
	id, err := NewChannelID()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.handleOpen(id); err != nil {
		t.Fatalf("open: %v", err)
	}
	m.mu.Lock()
	ch := m.channels[id]
	m.mu.Unlock()
	if ch == nil {
		t.Fatal("channel missing")
	}
	if err := ch.receive([]byte("payload")); err != nil {
		t.Fatalf("receive: %v", err)
	}
	if err := m.handleClose(id); err != nil {
		t.Fatalf("close: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := m.WaitChannel(ctx, id)
	if err != nil {
		t.Fatalf("claim early closed channel: %v", err)
	}
	buf := make([]byte, 7)
	if _, err := io.ReadFull(got, buf); err != nil {
		t.Fatalf("read buffered payload: %v", err)
	}
	if string(buf) != "payload" {
		t.Fatalf("payload = %q", buf)
	}
	if _, err := got.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("read after close = %v, want EOF", err)
	}
}

func TestMuxWaitChannelReportsContextCanceled(t *testing.T) {
	m := &Mux{
		channels: make(map[ChannelID]*Channel),
		waiters:  make(map[ChannelID][]chan *Channel),
		writeCh:  make(chan *frameBuffer, 8),
		done:     make(chan struct{}),
	}
	id, err := NewChannelID()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.WaitChannel(ctx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitChannel error = %v, want context.Canceled", err)
	}
}

func TestPayloadLinkRejectsDefaultChannel(t *testing.T) {
	a, _ := newMuxPair(t)
	link := newPayloadLink(a, 0)
	_, err := link.Receive(context.Background(), &protocol.TransferInfo{UUID: DefaultChannelID.String()}, 1, filepath.Join(t.TempDir(), "dest"), transport.ReceiveOptions{MaxSize: 1})
	if err == nil {
		t.Fatal("expected default channel UUID to be rejected")
	}
}

func TestMuxCloseStaysBehindData(t *testing.T) {
	m := &Mux{
		writeCh: make(chan *frameBuffer, 2),
		done:    make(chan struct{}),
	}
	id, err := NewChannelID()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.queueFrame(frameWrite, id, []byte("tail")); err != nil {
		t.Fatal(err)
	}
	if err := m.queueFrame(frameCloseChannel, id, nil); err != nil {
		t.Fatal(err)
	}
	if len(m.writeCh) != 2 {
		t.Fatalf("write queue length = %d, want 2 (data then close)", len(m.writeCh))
	}
}

func TestMuxQueuesControlSeparately(t *testing.T) {
	m := &Mux{
		writeCh:   make(chan *frameBuffer, 1),
		controlCh: make(chan *frameBuffer, 1),
		done:      make(chan struct{}),
	}
	id, err := NewChannelID()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.queueFrame(frameWrite, id, []byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := m.queueFrame(frameReadCredit, id, []byte{0, 1}); err != nil {
		t.Fatal(err)
	}
	if len(m.writeCh) != 1 || len(m.controlCh) != 1 {
		t.Fatalf("write/control queues = %d/%d, want 1/1", len(m.writeCh), len(m.controlCh))
	}
}

func TestMuxWriteQueueFailureRestoresCredit(t *testing.T) {
	m := &Mux{
		writeCh: make(chan *frameBuffer, 1),
		done:    make(chan struct{}),
	}
	m.writeCh <- &frameBuffer{b: []byte("occupied")}
	ch := newChannel(m, ChannelID{})
	ch.sendCredit = 1
	// A full queue now blocks until the write deadline instead of failing
	// immediately; an expired deadline exercises the rollback path.
	ch.writeDeadline = time.Now().Add(-time.Second)
	if _, err := ch.Write([]byte("x")); err == nil {
		t.Fatal("expected full write queue to fail")
	}
	if ch.sendCredit != 1 {
		t.Fatalf("send credit after queue failure = %d, want 1", ch.sendCredit)
	}
}

func TestMuxGrantReadRollsBackOnControlFailure(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	m := &Mux{
		conn:      left,
		channels:  make(map[ChannelID]*Channel),
		waiters:   make(map[ChannelID][]chan *Channel),
		writeCh:   make(chan *frameBuffer, 1),
		controlCh: make(chan *frameBuffer, 1),
		done:      make(chan struct{}),
	}
	m.controlCh <- &frameBuffer{b: []byte("occupied")}
	ch := newChannel(m, ChannelID{})
	if err := ch.grantRead(4); err == nil {
		t.Fatal("expected full control queue to fail")
	}
	if ch.readCredit != 0 {
		t.Fatalf("read credit after failed grant = %d, want 0", ch.readCredit)
	}
}

func TestMuxReadCreditBatching(t *testing.T) {
	a, b := newMuxPair(t)
	ca, cb := a.DefaultChannel(), b.DefaultChannel()
	ca.SetReadDeadline(time.Now().Add(5 * time.Second))
	cb.SetWriteDeadline(time.Now().Add(5 * time.Second))

	const total = 64 * 1024
	payload := make([]byte, total)
	for i := range payload {
		payload[i] = byte(i)
	}

	writeErr := make(chan error, 1)
	go func() { _, err := cb.Write(payload); writeErr <- err }()

	buf := make([]byte, 1)
	for i := 0; i < total; i++ {
		if _, err := io.ReadFull(ca, buf); err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if buf[0] != byte(i) {
			t.Fatalf("byte %d = %d, want %d", i, buf[0], byte(i))
		}
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("write: %v", err)
	}
	ca.mu.Lock()
	defer ca.mu.Unlock()
	if cap(ca.recv) != channelWindow {
		t.Fatalf("recv capacity = %d, want %d", cap(ca.recv), channelWindow)
	}
}

func TestMuxPartialReadKeepsBuffer(t *testing.T) {
	a, b := newMuxPair(t)
	ca, cb := a.DefaultChannel(), b.DefaultChannel()
	ca.SetReadDeadline(time.Now().Add(2 * time.Second))
	cb.SetWriteDeadline(time.Now().Add(2 * time.Second))

	payload := make([]byte, 100)
	for i := range payload {
		payload[i] = byte(i)
	}
	if _, err := cb.Write(payload); err != nil {
		t.Fatalf("write: %v", err)
	}
	first := make([]byte, 1)
	if _, err := io.ReadFull(ca, first); err != nil {
		t.Fatalf("read: %v", err)
	}
	ca.mu.Lock()
	capAfter := cap(ca.recv)
	ca.mu.Unlock()
	if capAfter != channelWindow {
		t.Fatalf("recv capacity after partial read = %d, want %d", capAfter, channelWindow)
	}
	rest := make([]byte, len(payload)-1)
	if _, err := io.ReadFull(ca, rest); err != nil {
		t.Fatalf("read rest: %v", err)
	}
	for i := range rest {
		if rest[i] != payload[i+1] {
			t.Fatalf("byte %d = %d, want %d", i+1, rest[i], payload[i+1])
		}
	}
}

func TestMuxDataQueueWaitsForSpace(t *testing.T) {
	m := &Mux{writeCh: make(chan *frameBuffer, 1), done: make(chan struct{})}
	m.writeCh <- &frameBuffer{}

	frame, err := m.buildFrame(frameWrite, ChannelID{}, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := m.queueDataFrame(frame, time.Now().Add(20*time.Millisecond)); err == nil {
		t.Fatal("expected the full queue to time out")
	}
	if elapsed := time.Since(start); elapsed < 10*time.Millisecond {
		t.Fatalf("queueDataFrame returned after %v, want it to wait", elapsed)
	}

	<-m.writeCh
	frame, err = m.buildFrame(frameWrite, ChannelID{}, []byte("y"))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.queueDataFrame(frame, time.Now().Add(time.Second)); err != nil {
		t.Fatalf("queueDataFrame after space: %v", err)
	}
	if len(m.writeCh) != 1 {
		t.Fatalf("write queue length = %d, want 1", len(m.writeCh))
	}
	<-m.writeCh
}

func TestParseChannelID(t *testing.T) {
	id, err := ParseChannelID(DefaultChannelID.String())
	if err != nil {
		t.Fatal(err)
	}
	if id != DefaultChannelID {
		t.Fatalf("round trip mismatch")
	}
	if _, err := ParseChannelID("not-a-uuid"); err == nil {
		t.Fatal("expected invalid UUID to fail")
	}
}

func TestPayloadLinkRoundTrip(t *testing.T) {
	a, b := newMuxPair(t)
	la, lb := newPayloadLink(a, 0), newPayloadLink(b, 0)
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	data := []byte("bluetooth payload")
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sender, err := la.PrepareSend(ctx, src, int64(len(data)))
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	defer sender.Close()
	dest := filepath.Join(dir, "dest")
	done := make(chan error, 1)
	go func() {
		_, err := lb.Receive(ctx, sender.TransferInfo(), int64(len(data)), dest, transport.ReceiveOptions{MaxSize: 1 << 20})
		done <- err
	}()
	if err := sender.Send(ctx, nil); err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("receive: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("received %q, want %q", got, data)
	}
}

func TestPayloadLinkReceiveUnknownSize(t *testing.T) {
	a, b := newMuxPair(t)
	lb := newPayloadLink(b, 0)
	ch, err := a.OpenChannel()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	data := []byte(strings.Repeat("kcd", 2000))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dest := filepath.Join(t.TempDir(), "dest")
	type result struct {
		n   int64
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := lb.Receive(ctx, &protocol.TransferInfo{UUID: ch.ID().String()}, -1, dest, transport.ReceiveOptions{MaxSize: 1 << 20})
		done <- result{n: n, err: err}
	}()
	if _, err := ch.Write(data); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := ch.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	res := <-done
	if res.err != nil {
		t.Fatalf("receive: %v", res.err)
	}
	if res.n != int64(len(data)) {
		t.Fatalf("received %d bytes, want %d", res.n, len(data))
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("received %q, want %q", got, data)
	}
}

func TestPayloadLinkReceiveUnknownSizeHonoursMaxSize(t *testing.T) {
	a, b := newMuxPair(t)
	lb := newPayloadLink(b, 0)
	ch, err := a.OpenChannel()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := lb.Receive(ctx, &protocol.TransferInfo{UUID: ch.ID().String()}, -1,
			filepath.Join(t.TempDir(), "dest"), transport.ReceiveOptions{MaxSize: 100})
		done <- err
	}()
	go func() {
		_, _ = ch.Write([]byte(strings.Repeat("x", 1000)))
		_ = ch.Close()
	}()
	if err := <-done; err == nil {
		t.Fatal("expected unknown-size payload over MaxSize to fail")
	}
}

func TestPayloadLinkReceiveIdleTimeout(t *testing.T) {
	a, b := newMuxPair(t)
	lb := newPayloadLink(b, 100*time.Millisecond)
	ch, err := a.OpenChannel()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := lb.Receive(ctx, &protocol.TransferInfo{UUID: ch.ID().String()}, -1,
			filepath.Join(t.TempDir(), "dest"), transport.ReceiveOptions{MaxSize: 1 << 20})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected idle receive to time out")
		}
		var netErr net.Error
		if !errors.As(err, &netErr) || !netErr.Timeout() {
			t.Fatalf("receive error = %v, want a timeout", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("receive did not time out")
	}
}

func TestPayloadLinkSendIdleTimeout(t *testing.T) {
	a, _ := newMuxPair(t)
	la := newPayloadLink(a, 100*time.Millisecond)
	src := filepath.Join(t.TempDir(), "src")
	data := []byte(strings.Repeat("x", 5000))
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sender, err := la.PrepareSend(ctx, src, int64(len(data)))
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	defer sender.Close()
	start := time.Now()
	err = sender.Send(ctx, nil)
	if err == nil {
		t.Fatal("expected idle send to time out")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("send took %v, want the idle timeout", elapsed)
	}
	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("send error = %v, want a timeout", err)
	}
}

func TestPayloadLinkRejectsTruncatedPayload(t *testing.T) {
	a, b := newMuxPair(t)
	lb := newPayloadLink(b, 0)
	ch, err := a.OpenChannel()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info := &protocol.TransferInfo{UUID: ch.ID().String()}
	done := make(chan error, 1)
	go func() {
		_, err := lb.Receive(ctx, info, 20, filepath.Join(t.TempDir(), "dest"), transport.ReceiveOptions{MaxSize: 1 << 20})
		done <- err
	}()
	if _, err := ch.Write([]byte("short")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := ch.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := <-done; err == nil {
		t.Fatal("expected truncated payload to fail")
	}
}
