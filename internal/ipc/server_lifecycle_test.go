package ipc

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kcd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func waitUnixListener(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		dialer := net.Dialer{Timeout: 50 * time.Millisecond}
		conn, err := dialer.DialContext(context.Background(), "unix", path)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("socket %s never became reachable", path)
}

func TestStartRefusesSecondDaemon(t *testing.T) {
	dir := shortSocketDir(t)
	path := filepath.Join(dir, "kcd.sock")
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	first := NewServer(path, nil, log.Nop())
	if err := first.Start(ctx1); err != nil {
		t.Fatalf("first start: %v", err)
	}
	waitUnixListener(t, path)

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	second := NewServer(path, nil, log.Nop())
	if err := second.Start(ctx2); err == nil {
		t.Fatal("second daemon started on the same socket")
	}
	waitUnixListener(t, path)
}

func TestStartReplacesStaleSocket(t *testing.T) {
	dir := shortSocketDir(t)
	path := filepath.Join(dir, "kcd.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close() // leave a stale path behind

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := NewServer(path, nil, log.Nop())
	if err := server.Start(ctx); err != nil {
		t.Fatalf("start over stale socket: %v", err)
	}
	waitUnixListener(t, path)
}

func TestCleanupPreservesReplacementSocket(t *testing.T) {
	dir := shortSocketDir(t)
	path := filepath.Join(dir, "kcd.sock")
	oldPath := filepath.Join(dir, "old.sock")
	if err := os.WriteFile(oldPath, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	oldInfo, err := os.Stat(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldPath, path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".new", []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}

	server := &Server{path: path, socketInfo: oldInfo, logger: log.Nop()}
	server.cleanupSocket(false)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("replacement socket was removed: %v", err)
	}
}

func TestSocketLiveReportsRefusedAsStale(t *testing.T) {
	dir := shortSocketDir(t)
	path := filepath.Join(dir, "kcd.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	live, err := socketLive(path)
	if err != nil || !live {
		t.Fatalf("live socket = %v, %v", live, err)
	}
	_ = ln.Close()
	live, err = socketLive(path)
	if err != nil {
		t.Fatalf("stale probe: %v", err)
	}
	if live {
		t.Fatal("closed listener reported as live")
	}
}

func TestSocketLiveRejectsMissingPath(t *testing.T) {
	live, err := socketLive(filepath.Join(shortSocketDir(t), "missing.sock"))
	if err != nil {
		t.Fatalf("missing probe: %v", err)
	}
	if live {
		t.Fatal("missing socket reported as live")
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing socket error leaked")
	}
}
