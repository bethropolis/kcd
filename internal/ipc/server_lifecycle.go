package ipc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/log"
)

// socketProbeTimeout bounds the liveness check before replacing a stale
// socket. A live listener answers immediately; a slow answer means another
// process is using the path, so it must not be removed.
const socketProbeTimeout = 250 * time.Millisecond

// Start binds the IPC socket and begins serving in the background. It returns
// bind/lock errors synchronously so daemon startup can fail instead of running
// without a control socket.
func (s *Server) Start(ctx context.Context) error {
	l, activated, err := s.bind(ctx)
	if err != nil {
		return err
	}
	s.done = make(chan error, 1)
	go func() {
		err := s.serve(ctx, l, activated)
		s.done <- err
		if err != nil {
			s.logger.Error("ipc server stopped", log.Error(err))
		}
	}()
	return nil
}

// Listen starts the server and blocks until the context ends or serving fails.
// Tests and embedders that want to own the lifecycle should call Start.
func (s *Server) Listen(ctx context.Context) error {
	if err := s.Start(ctx); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-s.done:
		return err
	}
}

func (s *Server) bind(ctx context.Context) (net.Listener, bool, error) {
	if s.path == config.DefaultSocketPath() {
		if l := activatedListener(); l != nil {
			if err := s.acquireLock(); err != nil {
				_ = l.Close()
				return nil, false, err
			}
			return l, true, nil
		}
	}

	if err := validateSocketPath(s.path); err != nil {
		return nil, false, err
	}

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, false, fmt.Errorf("ipc: create socket directory: %w", err)
	}
	if err := s.acquireLock(); err != nil {
		return nil, false, err
	}
	cleanupLock := true
	defer func() {
		if cleanupLock {
			s.releaseLock()
		}
	}()

	live, err := socketLive(s.path)
	if err != nil {
		return nil, false, fmt.Errorf("ipc: inspect socket %s: %w", s.path, err)
	}
	if live {
		return nil, false, fmt.Errorf("ipc: another daemon is listening on %s", s.path)
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, fmt.Errorf("ipc: remove stale socket: %w", err)
	}

	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "unix", s.path)
	if err != nil {
		return nil, false, fmt.Errorf("ipc: listen on %s: %w", s.path, err)
	}

	// Pin the socket to 0600: the process umask may be world-writable, and
	// the CLI has no other authentication layer.
	if err := os.Chmod(s.path, 0600); err != nil {
		_ = l.Close()
		return nil, false, fmt.Errorf("ipc: chmod socket: %w", err)
	}
	info, err := os.Stat(s.path)
	if err != nil {
		_ = l.Close()
		return nil, false, fmt.Errorf("ipc: stat socket: %w", err)
	}
	s.socketInfo = info
	cleanupLock = false
	return l, false, nil
}

func (s *Server) acquireLock() error {
	lockPath := s.path + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return fmt.Errorf("ipc: open lock %s: %w", lockPath, err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return fmt.Errorf("ipc: another daemon owns %s", lockPath)
		}
		return fmt.Errorf("ipc: lock %s: %w", lockPath, err)
	}
	s.lockFile = f
	return nil
}

func (s *Server) releaseLock() {
	if s.lockFile == nil {
		return
	}
	_ = unix.Flock(int(s.lockFile.Fd()), unix.LOCK_UN)
	_ = s.lockFile.Close()
	s.lockFile = nil
}

// socketLive reports whether path currently has a listening Unix socket.
// Only a refused/missing socket is considered stale; permission and timeout
// errors are returned so we never unlink a socket we cannot inspect.
func socketLive(path string) (bool, error) {
	dialer := net.Dialer{Timeout: socketProbeTimeout}
	conn, err := dialer.DialContext(context.Background(), "unix", path)
	if err == nil {
		_ = conn.Close()
		return true, nil
	}
	switch {
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENOENT), errors.Is(err, os.ErrNotExist):
		return false, nil
	case errors.Is(err, syscall.EACCES):
		return false, fmt.Errorf("permission denied probing socket: %w", err)
	default:
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return false, fmt.Errorf("timed out probing socket: %w", err)
		}
		return false, err
	}
}

func (s *Server) cleanupSocket(activated bool) {
	if !activated && s.socketInfo != nil {
		if info, err := os.Stat(s.path); err == nil && os.SameFile(info, s.socketInfo) {
			_ = os.Remove(s.path)
		}
	}
	s.socketInfo = nil
	s.releaseLock()
}
