package bluetooth

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// PayloadLink maps KDE Connect payloads onto multiplexer channels.
type PayloadLink struct {
	mux         *Mux
	idleTimeout time.Duration
}

func newPayloadLink(mux *Mux, idleTimeout time.Duration) *PayloadLink {
	return &PayloadLink{mux: mux, idleTimeout: idleTimeout}
}

// PrepareSend opens a channel and returns its UUID for the packet.
func (l *PayloadLink) PrepareSend(ctx context.Context, path string, size int64) (transport.PayloadSender, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if size < 0 || size > 1<<50 {
		return nil, fmt.Errorf("bluetooth: invalid payload size %d", size)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("bluetooth: stat payload: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return nil, fmt.Errorf("bluetooth: payload size changed (%d != %d)", info.Size(), size)
	}
	ch, err := l.mux.OpenChannel()
	if err != nil {
		return nil, err
	}
	return &payloadSender{ch: ch, path: path, size: size, idleTimeout: l.idleTimeout}, nil
}

// Receive waits for the channel named by info.UUID and writes exactly size bytes.
func (l *PayloadLink) Receive(ctx context.Context, info *protocol.TransferInfo, size int64, dest string, opts transport.ReceiveOptions) (int64, error) {
	if info == nil || info.UUID == "" {
		return 0, fmt.Errorf("bluetooth: payload transfer info has no UUID")
	}
	if opts.MaxSize <= 0 || opts.MaxSize > 1<<50 || size < -1 || size > opts.MaxSize {
		return 0, fmt.Errorf("bluetooth: invalid payload size %d (limit %d)", size, opts.MaxSize)
	}
	id, err := ParseChannelID(info.UUID)
	if err != nil {
		return 0, err
	}
	if id == DefaultChannelID {
		return 0, fmt.Errorf("bluetooth: payload cannot use the default channel")
	}
	ch, err := l.mux.WaitChannel(ctx, id)
	if err != nil {
		return 0, err
	}
	defer ch.Close()

	// An unknown size (-1) streams until the channel EOF, so only the known
	// cases can be checked against the destination filesystem.
	if size >= 0 {
		if err := transport.CheckFreeSpace(filepath.Dir(dest), size); err != nil {
			return 0, err
		}
	}
	perm := opts.Perm
	if perm == 0 {
		perm = 0600
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".kcd-transfer-*")
	if err != nil {
		return 0, fmt.Errorf("bluetooth: create temporary file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return 0, fmt.Errorf("bluetooth: set temporary file permissions: %w", err)
	}

	cancelDone := make(chan struct{})
	defer close(cancelDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = ch.Close()
		case <-cancelDone:
		}
	}()

	conn := transport.WithIdleTimeout(NewStreamConn(ch, Addr{}, Addr{}), l.idleTimeout)
	limit := opts.MaxSize
	if size >= 0 {
		limit = size
	}
	var progress io.Writer
	if opts.OnProgress != nil {
		progress = &payloadProgress{total: size, fn: opts.OnProgress}
	}
	src := io.LimitReader(conn, limit+1)
	if progress != nil {
		src = io.TeeReader(src, progress)
	}
	buf := make([]byte, 32*1024)
	n, copyErr := io.CopyBuffer(tmp, src, buf)
	if copyErr == nil && n > limit {
		copyErr = fmt.Errorf("payload exceeds limit %d", limit)
	}
	if copyErr == nil && size >= 0 && n != size {
		copyErr = fmt.Errorf("payload truncated (%d/%d bytes)", n, size)
	}
	if copyErr != nil {
		tmp.Close()
		return n, fmt.Errorf("bluetooth: receive payload: %w", copyErr)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return n, fmt.Errorf("bluetooth: sync payload: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return n, fmt.Errorf("bluetooth: close payload: %w", err)
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return n, fmt.Errorf("bluetooth: replace destination: %w", err)
	}
	return n, nil
}

type payloadSender struct {
	ch          *Channel
	path        string
	size        int64
	idleTimeout time.Duration

	closeOnce sync.Once
	closeErr  error
}

func (s *payloadSender) TransferInfo() *protocol.TransferInfo {
	return &protocol.TransferInfo{UUID: s.ch.ID().String()}
}

func (s *payloadSender) Send(ctx context.Context, onProgress func(sent, total int64)) error {
	defer s.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(s.path)
	if err != nil {
		return fmt.Errorf("bluetooth: open payload: %w", err)
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return fmt.Errorf("bluetooth: stat payload: %w", err)
	}
	if !stat.Mode().IsRegular() || stat.Size() != s.size {
		return fmt.Errorf("bluetooth: payload size changed (%d != %d)", stat.Size(), s.size)
	}
	cancelDone := make(chan struct{})
	defer close(cancelDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = s.ch.Close()
		case <-cancelDone:
		}
	}()
	conn := transport.WithIdleTimeout(NewStreamConn(s.ch, Addr{}, Addr{}), s.idleTimeout)
	var dst io.Writer = conn
	if onProgress != nil {
		dst = io.MultiWriter(conn, &payloadProgress{total: s.size, fn: onProgress})
	}
	buf := make([]byte, 32*1024)
	n, copyErr := io.CopyBuffer(dst, io.LimitReader(f, s.size+1), buf)
	if copyErr == nil && n > s.size {
		copyErr = fmt.Errorf("payload exceeds declared size %d", s.size)
	}
	if copyErr == nil && n != s.size {
		copyErr = fmt.Errorf("payload truncated (%d/%d bytes)", n, s.size)
	}
	if copyErr != nil {
		return fmt.Errorf("bluetooth: send payload: %w", copyErr)
	}
	return nil
}

func (s *payloadSender) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.ch.Close() })
	return s.closeErr
}

type payloadProgress struct {
	total   int64
	current int64
	fn      func(int64, int64)
}

func (p *payloadProgress) Write(b []byte) (int, error) {
	p.current += int64(len(b))
	p.fn(p.current, p.total)
	return len(b), nil
}
