package bluetooth

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// The KDE Connect Bluetooth backend multiplexes one RFCOMM stream into
// channels. These constants mirror the upstream v1 implementation.
const (
	frameProtocolVersion byte = 0
	frameOpenChannel     byte = 1
	frameCloseChannel    byte = 2
	frameReadCredit      byte = 3
	frameWrite           byte = 4

	frameHeaderLen = 19
	channelBuffer  = 4096
	// Android and the KDE desktop both use a 4096-byte channel buffer. Granting
	// more read credit lets their fixed-size write buffers overflow; keep the
	// window equal to the frame size.
	channelWindow    = channelBuffer
	maxChannels      = 64
	maxRecentClosed  = 64
	maxChannelCredit = 1 << 20
	writeQueueSize   = 256
	controlQueueSize = 256
	// closeFrameTimeout bounds how long Close waits for queue space. A CLOSE
	// that never reaches the peer strands the channel on its side.
	closeFrameTimeout = 5 * time.Second
)

// ChannelID is the 16-byte UUID identifying a multiplexed channel.
type ChannelID [16]byte

// DefaultChannelID is the implicit channel that carries KDE Connect packets.
var DefaultChannelID = mustParseChannelID("a0d0aaf4-1072-4d81-aa35-902a954b1266")

// Frames are copied into the write queue and released after the writer sends
// them. Pooling keeps a busy payload channel from allocating a fresh ~4 KiB
// frame for every 4 KiB of file data. A pointer wrapper keeps staticcheck
// SA6002 clean while reusing both the slice and its header.
type frameBuffer struct {
	b []byte
}

var framePool = sync.Pool{
	New: func() any { return &frameBuffer{b: make([]byte, 0, frameHeaderLen+channelBuffer)} },
}

var waitTimerPool = sync.Pool{
	New: func() any { return time.NewTimer(time.Hour) },
}

func acquireFrame(n int) *frameBuffer {
	fb := framePool.Get().(*frameBuffer)
	if cap(fb.b) < n {
		fb.b = make([]byte, n)
	}
	fb.b = fb.b[:n]
	return fb
}

func releaseFrame(fb *frameBuffer) {
	if cap(fb.b) >= frameHeaderLen+channelBuffer {
		fb.b = fb.b[:0]
		framePool.Put(fb)
	}
}

func mustParseChannelID(s string) ChannelID {
	id, err := ParseChannelID(s)
	if err != nil {
		panic(err)
	}
	return id
}

// ParseChannelID parses the canonical 8-4-4-4-12 UUID form.
func ParseChannelID(s string) (ChannelID, error) {
	var id ChannelID
	clean := strings.ReplaceAll(s, "-", "")
	if len(clean) != 32 {
		return id, fmt.Errorf("bluetooth: invalid channel UUID %q", s)
	}
	raw, err := hex.DecodeString(clean)
	if err != nil {
		return id, fmt.Errorf("bluetooth: invalid channel UUID %q: %w", s, err)
	}
	copy(id[:], raw)
	return id, nil
}

// NewChannelID returns a random channel UUID, never the default channel.
func NewChannelID() (ChannelID, error) {
	for {
		var id ChannelID
		if _, err := rand.Read(id[:]); err != nil {
			return id, fmt.Errorf("bluetooth: generate channel UUID: %w", err)
		}
		if id != DefaultChannelID {
			return id, nil
		}
	}
}

// String renders the canonical UUID form.
func (id ChannelID) String() string {
	s := hex.EncodeToString(id[:])
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}

// ErrMuxClosed indicates that the multiplexer or its RFCOMM stream is closed.
var ErrMuxClosed = errors.New("bluetooth: multiplexer closed")

// Mux implements the version-1 channel multiplexer.
type Mux struct {
	conn net.Conn

	mu           sync.Mutex
	channels     map[ChannelID]*Channel
	waiters      map[ChannelID][]chan *Channel
	recentClosed map[ChannelID]*Channel
	recentOrder  []ChannelID
	version      bool
	closed       bool
	closeErr     error

	writeCh   chan *frameBuffer
	controlCh chan *frameBuffer
	done      chan struct{}
	closeOnce sync.Once
	onClose   func()
}

// NewMux starts a multiplexer and immediately advertises protocol version 1.
// Both the reader and writer own goroutines; Close must be called to stop them.
func NewMux(conn net.Conn) *Mux {
	m := &Mux{
		conn:         conn,
		channels:     make(map[ChannelID]*Channel),
		waiters:      make(map[ChannelID][]chan *Channel),
		recentClosed: make(map[ChannelID]*Channel),
		writeCh:      make(chan *frameBuffer, writeQueueSize),
		controlCh:    make(chan *frameBuffer, controlQueueSize),
		done:         make(chan struct{}),
	}
	def := newChannel(m, DefaultChannelID)
	def.delivered = true
	m.channels[DefaultChannelID] = def
	def.readCredit = channelWindow
	go m.writerLoop()
	go m.readerLoop()
	// The default channel is implicit; only the version and initial credit
	// are sent. An explicit OPEN for it would be a duplicate on the peer.
	if err := m.sendVersion(); err != nil {
		m.fail(err)
	}
	if err := m.sendCredit(DefaultChannelID, channelWindow); err != nil {
		m.fail(err)
	}
	return m
}

// DefaultChannel returns the packet channel.
func (m *Mux) DefaultChannel() *Channel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.channels[DefaultChannelID]
}

// OpenChannel allocates and advertises a new payload channel.
func (m *Mux) OpenChannel() (*Channel, error) {
	id, err := NewChannelID()
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.closed {
		err = m.closeErr
		m.mu.Unlock()
		return nil, err
	}
	if len(m.channels) >= maxChannels {
		m.mu.Unlock()
		return nil, fmt.Errorf("bluetooth: channel limit reached")
	}
	ch := newChannel(m, id)
	ch.delivered = true
	m.channels[id] = ch
	m.mu.Unlock()

	if err := m.queueFrame(frameOpenChannel, id, nil); err != nil {
		m.removeChannel(id)
		ch.closeLocal()
		return nil, err
	}
	if err := ch.grantRead(channelWindow); err != nil {
		m.removeChannel(id)
		ch.closeLocal()
		return nil, err
	}
	return ch, nil
}

// WaitChannel waits for an inbound OPEN frame for id. A peer may open, fill,
// and close a small payload channel before the application reaches this call,
// so recently closed undelivered channels remain claimable for a short while.
func (m *Mux) WaitChannel(ctx context.Context, id ChannelID) (*Channel, error) {
	m.mu.Lock()
	if ch := m.channels[id]; ch != nil {
		ch.delivered = true
		m.mu.Unlock()
		return ch, nil
	}
	if ch := m.recentClosed[id]; ch != nil {
		m.forgetRecentLocked(id)
		m.mu.Unlock()
		return ch, nil
	}
	if m.closed {
		err := m.closeErr
		m.mu.Unlock()
		return nil, err
	}
	if len(m.waiters[id]) > 0 {
		m.mu.Unlock()
		return nil, fmt.Errorf("bluetooth: channel %s already has a waiter", id)
	}
	wait := make(chan *Channel, 1)
	m.waiters[id] = append(m.waiters[id], wait)
	m.mu.Unlock()

	select {
	case ch := <-wait:
		if ch == nil {
			return nil, ErrMuxClosed
		}
		return ch, nil
	case <-m.done:
		return nil, ErrMuxClosed
	case <-ctx.Done():
		m.removeWaiter(id, wait)
		select {
		case ch := <-wait:
			if ch != nil {
				_ = ch.Close()
			}
		default:
		}
		return nil, fmt.Errorf("bluetooth: waiting for channel: %w", ctx.Err())
	}
}

// forgetRecentLocked removes a claimable closed channel. Caller holds m.mu.
func (m *Mux) forgetRecentLocked(id ChannelID) {
	if _, ok := m.recentClosed[id]; !ok {
		return
	}
	delete(m.recentClosed, id)
	for i, candidate := range m.recentOrder {
		if candidate == id {
			m.recentOrder = append(m.recentOrder[:i], m.recentOrder[i+1:]...)
			return
		}
	}
}

// rememberClosedLocked keeps a channel that closed before any application
// claimed it. Without this, a fast payload stream can finish before the
// receiving plugin calls WaitChannel and the transfer is lost. Caller holds
// m.mu; the bound prevents a peer from growing the map indefinitely.
func (m *Mux) rememberClosedLocked(id ChannelID, ch *Channel) {
	m.forgetRecentLocked(id)
	if m.recentClosed == nil {
		m.recentClosed = make(map[ChannelID]*Channel)
	}
	m.recentClosed[id] = ch
	m.recentOrder = append(m.recentOrder, id)
	for len(m.recentOrder) > maxRecentClosed {
		oldest := m.recentOrder[0]
		m.recentOrder = m.recentOrder[1:]
		delete(m.recentClosed, oldest)
	}
}

func (m *Mux) removeWaiter(id ChannelID, wait chan *Channel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	waits := m.waiters[id]
	for i, candidate := range waits {
		if candidate == wait {
			waits = append(waits[:i], waits[i+1:]...)
			break
		}
	}
	if len(waits) == 0 {
		delete(m.waiters, id)
	} else {
		m.waiters[id] = waits
	}
}

// Close terminates the multiplexer and all channels.
func (m *Mux) Close() error {
	m.fail(ErrMuxClosed)
	return nil
}

// Err returns the cause of the first mux shutdown, or nil while it is open.
// Link cleanup logs this so a remote EOF is not mistaken for a local close.
func (m *Mux) Err() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closeErr
}

// SetOnClose installs a callback for the first mux shutdown. It is used by
// the manager to forget a link even when the stream closes outside Link.Close.
func (m *Mux) SetOnClose(fn func()) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		fn()
		return
	}
	m.onClose = fn
	m.mu.Unlock()
}

func (m *Mux) fail(err error) {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.closeErr = err
		channels := make([]*Channel, 0, len(m.channels))
		for _, ch := range m.channels {
			channels = append(channels, ch)
		}
		m.channels = make(map[ChannelID]*Channel)
		m.waiters = make(map[ChannelID][]chan *Channel)
		m.recentClosed = make(map[ChannelID]*Channel)
		m.recentOrder = nil
		onClose := m.onClose
		m.mu.Unlock()
		close(m.done)
		_ = m.conn.Close()
		for _, ch := range channels {
			ch.closeLocal()
		}
		if onClose != nil {
			onClose()
		}
	})
}

func (m *Mux) sendVersion() error {
	var payload [4]byte
	binary.BigEndian.PutUint16(payload[0:2], 1)
	binary.BigEndian.PutUint16(payload[2:4], 1)
	return m.queueFrame(frameProtocolVersion, ChannelID{}, payload[:])
}

func (m *Mux) sendCredit(id ChannelID, credit int) error {
	if credit <= 0 || credit > 0xffff {
		return fmt.Errorf("bluetooth: invalid credit %d", credit)
	}
	var payload [2]byte
	binary.BigEndian.PutUint16(payload[:], uint16(credit))
	return m.queueFrame(frameReadCredit, id, payload[:])
}

func (m *Mux) buildFrame(typ byte, id ChannelID, payload []byte) (*frameBuffer, error) {
	if len(payload) > 0xffff {
		return nil, fmt.Errorf("bluetooth: frame payload too large")
	}
	frame := acquireFrame(frameHeaderLen + len(payload))
	b := frame.b
	b[0] = typ
	binary.BigEndian.PutUint16(b[1:3], uint16(len(payload)))
	copy(b[3:frameHeaderLen], id[:])
	copy(b[frameHeaderLen:], payload)
	return frame, nil
}

func (m *Mux) queueFrame(typ byte, id ChannelID, payload []byte) error {
	frame, err := m.buildFrame(typ, id, payload)
	if err != nil {
		return err
	}
	// CLOSE shares the data queue with WRITE. Moving it to the priority
	// control queue would let it overtake already-queued payload bytes, and
	// the peer would then discard the tail as writes for a closed channel.
	if typ == frameWrite || typ == frameCloseChannel {
		return m.queueDataFrame(frame, time.Time{})
	}
	select {
	case m.controlCh <- frame:
		return nil
	case <-m.done:
		releaseFrame(frame)
		return ErrMuxClosed
	default:
		// Control frames must never be dropped: losing READ credit stalls the
		// peer forever. Batching keeps normal reads from filling this queue.
		releaseFrame(frame)
		err := fmt.Errorf("bluetooth: control queue full")
		m.fail(err)
		return err
	}
}

// queueDataFrame waits for space in the data queue instead of failing on a
// transient burst. A full queue is backpressure: the writer goroutine is still
// draining frames to the peer. A zero deadline waits indefinitely.
func (m *Mux) queueDataFrame(frame *frameBuffer, deadline time.Time) error {
	if deadline.IsZero() {
		select {
		case m.writeCh <- frame:
			return nil
		case <-m.done:
			releaseFrame(frame)
			return ErrMuxClosed
		}
	}
	wait := time.Until(deadline)
	if wait <= 0 {
		releaseFrame(frame)
		return timeoutError{read: false}
	}
	// Space is usually already available; skip the timer on the fast path.
	select {
	case m.writeCh <- frame:
		return nil
	case <-m.done:
		releaseFrame(frame)
		return ErrMuxClosed
	default:
	}
	timer := waitTimerPool.Get().(*time.Timer)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(wait)
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		waitTimerPool.Put(timer)
	}()
	select {
	case m.writeCh <- frame:
		return nil
	case <-m.done:
		releaseFrame(frame)
		return ErrMuxClosed
	case <-timer.C:
		releaseFrame(frame)
		return timeoutError{read: false}
	}
}

func (m *Mux) writerLoop() {
	writeFrame := func(frame *frameBuffer) bool {
		err := writeFull(m.conn, frame.b)
		releaseFrame(frame)
		if err != nil {
			m.fail(fmt.Errorf("bluetooth: write frame: %w", err))
			return false
		}
		return true
	}
	for {
		// Control frames take priority. READ credit in particular must not sit
		// behind a burst of payload writes.
		select {
		case frame := <-m.controlCh:
			if !writeFrame(frame) {
				return
			}
			continue
		case <-m.done:
			return
		default:
		}
		select {
		case frame := <-m.controlCh:
			if !writeFrame(frame) {
				return
			}
		case frame := <-m.writeCh:
			if !writeFrame(frame) {
				return
			}
		case <-m.done:
			return
		}
	}
}

func (m *Mux) readerLoop() {
	header := make([]byte, frameHeaderLen)
	// handleFrame copies WRITE payloads into the channel buffer and only reads
	// control payloads, so one frame buffer can be reused for the link's life.
	payload := make([]byte, channelBuffer)
	for {
		if _, err := io.ReadFull(m.conn, header); err != nil {
			m.fail(fmt.Errorf("bluetooth: read frame header: %w", err))
			return
		}
		typ := header[0]
		length := int(binary.BigEndian.Uint16(header[1:3]))
		var id ChannelID
		copy(id[:], header[3:frameHeaderLen])
		if length > channelBuffer {
			m.fail(fmt.Errorf("bluetooth: frame length %d exceeds channel buffer", length))
			return
		}
		payload = payload[:length]
		if _, err := io.ReadFull(m.conn, payload); err != nil {
			m.fail(fmt.Errorf("bluetooth: read frame payload: %w", err))
			return
		}
		if err := m.handleFrame(typ, id, payload); err != nil {
			m.fail(err)
			return
		}
	}
}

func (m *Mux) handleFrame(typ byte, id ChannelID, payload []byte) error {
	m.mu.Lock()
	if !m.version {
		if typ != frameProtocolVersion {
			m.mu.Unlock()
			return fmt.Errorf("bluetooth: first frame is not a protocol version")
		}
		if len(payload) < 4 {
			m.mu.Unlock()
			return fmt.Errorf("bluetooth: short protocol version frame")
		}
		low := binary.BigEndian.Uint16(payload[0:2])
		high := binary.BigEndian.Uint16(payload[2:4])
		if low > 1 || high < 1 {
			m.mu.Unlock()
			return fmt.Errorf("bluetooth: unsupported multiplexer version %d-%d", low, high)
		}
		m.version = true
		m.mu.Unlock()
		return nil
	}
	if typ == frameProtocolVersion {
		m.mu.Unlock()
		return fmt.Errorf("bluetooth: duplicate protocol version frame")
	}
	ch := m.channels[id]
	m.mu.Unlock()

	switch typ {
	case frameOpenChannel:
		if len(payload) != 0 {
			return fmt.Errorf("bluetooth: OPEN channel payload must be empty")
		}
		return m.handleOpen(id)
	case frameCloseChannel:
		if len(payload) != 0 {
			return fmt.Errorf("bluetooth: CLOSE channel payload must be empty")
		}
		return m.handleClose(id)
	case frameReadCredit:
		if len(payload) != 2 {
			return fmt.Errorf("bluetooth: READ frame length must be 2")
		}
		if ch == nil {
			return nil
		}
		return ch.addCredit(int(binary.BigEndian.Uint16(payload)))
	case frameWrite:
		if ch == nil {
			return nil
		}
		return ch.receive(payload)
	default:
		return fmt.Errorf("bluetooth: unknown frame type %d", typ)
	}
}

func (m *Mux) handleOpen(id ChannelID) error {
	if id == DefaultChannelID {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrMuxClosed
	}
	if _, exists := m.channels[id]; exists {
		m.mu.Unlock()
		return fmt.Errorf("bluetooth: duplicate OPEN for channel %s", id)
	}
	if len(m.channels) >= maxChannels {
		m.mu.Unlock()
		return fmt.Errorf("bluetooth: channel limit reached")
	}
	ch := newChannel(m, id)
	ch.delivered = len(m.waiters[id]) > 0
	m.channels[id] = ch
	waits := m.waiters[id]
	delete(m.waiters, id)
	m.mu.Unlock()
	if err := ch.grantRead(channelWindow); err != nil {
		m.removeChannel(id)
		ch.closeLocal()
		return err
	}
	for i, wait := range waits {
		if i == 0 {
			wait <- ch
			continue
		}
		// Defensive cleanup for waiters registered by an older code path.
		// WaitChannel now rejects a second waiter for the same UUID.
		select {
		case wait <- nil:
		default:
		}
	}
	return nil
}

func (m *Mux) handleClose(id ChannelID) error {
	m.mu.Lock()
	ch := m.channels[id]
	delete(m.channels, id)
	if ch != nil && !ch.delivered {
		m.rememberClosedLocked(id, ch)
	}
	m.mu.Unlock()
	if ch != nil {
		ch.closeLocal()
	}
	return nil
}

func (m *Mux) removeChannel(id ChannelID) {
	m.mu.Lock()
	delete(m.channels, id)
	m.mu.Unlock()
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// Channel is one bidirectional stream on a multiplexer.
type Channel struct {
	id  ChannelID
	mux *Mux

	mu         sync.Mutex
	recv       []byte
	recvClosed bool
	closed     bool
	// delivered is guarded by mux.mu: true once the application holds this
	// channel, so a later CLOSE can drop it instead of parking it for a waiter.
	delivered  bool
	sendCredit int64
	readCredit int64
	// pendingReadCredit holds bytes the consumer has consumed but whose READ
	// credit has not reached the peer yet. Batching keeps a trickle reader
	// from queueing one control frame per Read.
	pendingReadCredit int
	readNotify        chan struct{}
	writeNotify       chan struct{}
	readDeadline      time.Time
	writeDeadline     time.Time
}

func newChannel(m *Mux, id ChannelID) *Channel {
	return &Channel{
		id:          id,
		mux:         m,
		readNotify:  make(chan struct{}, 1),
		writeNotify: make(chan struct{}, 1),
		recv:        make([]byte, 0, channelWindow),
	}
}

// ID returns the channel UUID.
func (c *Channel) ID() ChannelID { return c.id }

func (c *Channel) signalRead() {
	select {
	case c.readNotify <- struct{}{}:
	default:
	}
}

func (c *Channel) signalWrite() {
	select {
	case c.writeNotify <- struct{}{}:
	default:
	}
}

func (c *Channel) addCredit(n int) error {
	if n <= 0 {
		return fmt.Errorf("bluetooth: invalid READ credit")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.sendCredit += int64(n)
	if c.sendCredit > maxChannelCredit {
		return fmt.Errorf("bluetooth: channel credit overflow")
	}
	c.signalWrite()
	return nil
}

// grantRead increases the peer's write allowance and sends a READ frame.
func (c *Channel) grantRead(n int) error {
	if n <= 0 {
		return fmt.Errorf("bluetooth: invalid read credit")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	// Reserve the credit while we build the READ frame. Reserve first so a
	// concurrent receive cannot race past the maximum, but do not publish it
	// to the peer until the control frame is queued.
	if c.readCredit+int64(n) > maxChannelCredit {
		c.mu.Unlock()
		return fmt.Errorf("bluetooth: channel read credit overflow")
	}
	c.readCredit += int64(n)
	c.mu.Unlock()

	if err := c.mux.sendCredit(c.id, n); err != nil {
		// The READ never left this side. Give the reservation back so a
		// transient control-queue failure cannot permanently consume credit.
		c.mu.Lock()
		c.readCredit -= int64(n)
		if c.readCredit < 0 {
			c.readCredit = 0
		}
		c.mu.Unlock()
		return err
	}
	return nil
}

func (c *Channel) receive(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.recvClosed {
		return nil
	}
	if int64(len(data)) > c.readCredit {
		return fmt.Errorf("bluetooth: WRITE exceeds granted read credit")
	}
	if len(data) > channelBuffer || len(c.recv)+len(data) > channelWindow {
		return fmt.Errorf("bluetooth: channel receive buffer overflow")
	}
	// The peer consumed credit before writing; grant more after Read consumes.
	c.readCredit -= int64(len(data))
	c.recv = append(c.recv, data...)
	c.signalRead()
	return nil
}

// Read consumes buffered bytes and returns read credit to the peer.
func (c *Channel) Read(p []byte) (int, error) {
	for {
		c.mu.Lock()
		if len(c.recv) > 0 {
			n := copy(p, c.recv)
			if n == len(c.recv) {
				c.recv = c.recv[:0]
			} else {
				// Shift the tail in place instead of reslicing. Reslicing
				// shrinks cap and makes the next receive allocate a new 4 KiB
				// buffer, losing the zero-alloc hot path.
				copy(c.recv, c.recv[n:])
				c.recv = c.recv[:len(c.recv)-n]
			}
			c.pendingReadCredit += n
			// One READ frame per tiny read overflows the control queue and
			// fails the whole link. Flush at half a window, or when the
			// consumer has drained the buffer and may otherwise wait for bytes
			// the peer is not yet allowed to send.
			grant := 0
			if c.pendingReadCredit >= channelWindow/2 || len(c.recv) == 0 {
				grant = c.pendingReadCredit
				c.pendingReadCredit = 0
			}
			c.mu.Unlock()
			if grant > 0 {
				if err := c.grantRead(grant); err != nil {
					// Keep the credit for the next flush; grantRead already
					// rolled back its reservation.
					c.mu.Lock()
					c.pendingReadCredit += grant
					c.mu.Unlock()
					return n, fmt.Errorf("bluetooth: grant read credit: %w", err)
				}
			}
			return n, nil
		}
		if c.recvClosed || c.closed {
			c.mu.Unlock()
			return 0, io.EOF
		}
		deadline := c.readDeadline
		notify := c.readNotify
		c.mu.Unlock()

		if err := waitNotify(notify, c.mux.done, deadline, true); err != nil {
			return 0, err
		}
	}
}

// Write sends data in channel-sized WRITE frames, respecting peer credit.
func (c *Channel) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		n, err := c.writeChunk(p[written:])
		written += n
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

func (c *Channel) writeChunk(p []byte) (int, error) {
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return 0, ErrMuxClosed
		}
		if c.sendCredit > 0 {
			n := len(p)
			if n > channelBuffer {
				n = channelBuffer
			}
			if int64(n) > c.sendCredit {
				n = int(c.sendCredit)
			}
			c.sendCredit -= int64(n)
			deadline := c.writeDeadline
			c.mu.Unlock()
			frame, err := c.mux.buildFrame(frameWrite, c.id, p[:n])
			if err == nil {
				err = c.mux.queueDataFrame(frame, deadline)
			}
			if err != nil {
				// The WRITE never left this side; restore the reservation so
				// a transient queue error cannot permanently eat credit.
				c.mu.Lock()
				c.sendCredit += int64(n)
				c.signalWrite()
				c.mu.Unlock()
				return 0, err
			}
			return n, nil
		}
		deadline := c.writeDeadline
		notify := c.writeNotify
		c.mu.Unlock()
		if err := waitNotify(notify, c.mux.done, deadline, false); err != nil {
			return 0, err
		}
	}
}

// Close closes the channel and tells the peer.
func (c *Channel) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.recvClosed = true
	c.mu.Unlock()
	c.mux.removeChannel(c.id)
	c.signalRead()
	c.signalWrite()
	if c.id == DefaultChannelID {
		return c.mux.Close()
	}
	frame, err := c.mux.buildFrame(frameCloseChannel, c.id, nil)
	if err == nil {
		err = c.mux.queueDataFrame(frame, time.Now().Add(closeFrameTimeout))
	}
	if err != nil {
		// Without a CLOSE the peer would keep a half-dead channel forever.
		c.mux.fail(fmt.Errorf("bluetooth: queue channel close: %w", err))
		return err
	}
	return nil
}

func (c *Channel) closeLocal() {
	c.mu.Lock()
	c.closed = true
	c.recvClosed = true
	c.mu.Unlock()
	c.signalRead()
	c.signalWrite()
}

// SetReadDeadline bounds future reads. A zero time clears the deadline.
func (c *Channel) SetReadDeadline(t time.Time) {
	c.mu.Lock()
	c.readDeadline = t
	c.mu.Unlock()
	c.signalRead()
}

// SetWriteDeadline bounds future writes. A zero time clears the deadline.
func (c *Channel) SetWriteDeadline(t time.Time) {
	c.mu.Lock()
	c.writeDeadline = t
	c.mu.Unlock()
	c.signalWrite()
}

func waitNotify(notify, done <-chan struct{}, deadline time.Time, read bool) error {
	if deadline.IsZero() {
		select {
		case <-notify:
			return nil
		case <-done:
			return ErrMuxClosed
		}
	}
	wait := time.Until(deadline)
	if wait <= 0 {
		return timeoutError{read: read}
	}
	// Credit or data is usually already available on the fast path. Check
	// before allocating a timer, which otherwise dominates frame costs.
	select {
	case <-notify:
		return nil
	case <-done:
		return ErrMuxClosed
	default:
	}
	timer := waitTimerPool.Get().(*time.Timer)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(wait)
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		waitTimerPool.Put(timer)
	}()
	select {
	case <-notify:
		return nil
	case <-done:
		return ErrMuxClosed
	case <-timer.C:
		return timeoutError{read: read}
	}
}

type timeoutError struct{ read bool }

func (e timeoutError) Error() string {
	if e.read {
		return "bluetooth: read timeout"
	}
	return "bluetooth: write timeout"
}
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }
