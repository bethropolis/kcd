package share

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/testutil"
)

type failingSender struct {
	*testutil.FakeSender
	err error
}

func (f failingSender) Send(*protocol.Packet) error { return f.err }

func shareTestPlugin(t *testing.T) *SharePlugin {
	t.Helper()
	cfg := config.Defaults().Share
	cfg.AcceptTimeoutSecs = 1
	return NewSharePlugin(t.TempDir(), cfg, nil, nil, log.Nop())
}

func writeTempFile(t *testing.T, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clipboard-test.png")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitDone(t *testing.T, done <-chan struct{}, calls *atomic.Int32) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("onDone was never called")
	}
	// Give a buggy second call a chance to land before counting.
	time.Sleep(100 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("onDone called %d times, want exactly 1", got)
	}
}

func TestSendFileOnDoneStatError(t *testing.T) {
	p := shareTestPlugin(t)
	dev := testutil.NewFakeSender("phone")
	var calls atomic.Int32
	done := make(chan struct{})
	onDone := func() {
		if calls.Add(1) == 1 {
			close(done)
		}
	}
	err := p.SendFile(context.Background(), dev, filepath.Join(t.TempDir(), "missing.png"), WithOnDone(onDone))
	if err == nil {
		t.Fatal("expected stat error")
	}
	waitDone(t, done, &calls)
}

func TestSendFileOnDoneAfterTransferTimeout(t *testing.T) {
	p := shareTestPlugin(t)
	dev := testutil.NewFakeSender("phone")
	path := writeTempFile(t, []byte("fake-png"))
	var calls atomic.Int32
	done := make(chan struct{})
	onDone := func() {
		if calls.Add(1) == 1 {
			close(done)
		}
		_ = os.Remove(path)
	}
	if err := p.SendFile(context.Background(), dev, path, WithOnDone(onDone)); err != nil {
		t.Fatalf("SendFile: %v", err)
	}
	// No phone connects to the legacy listener, so the goroutine ends at
	// the accept timeout and onDone removes the file.
	waitDone(t, done, &calls)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file still present after onDone (stat err %v)", err)
	}
}

func TestSendFileOnDoneExactlyOnceOnSendError(t *testing.T) {
	p := shareTestPlugin(t)
	dev := failingSender{FakeSender: testutil.NewFakeSender("phone"), err: errors.New("send boom")}
	path := writeTempFile(t, []byte("fake-png"))
	var calls atomic.Int32
	done := make(chan struct{})
	onDone := func() {
		if calls.Add(1) == 1 {
			close(done)
		}
		_ = os.Remove(path)
	}
	if err := p.SendFile(context.Background(), dev, path, WithOnDone(onDone)); err == nil {
		t.Fatal("expected dev.Send error")
	}
	waitDone(t, done, &calls)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file still present after onDone (stat err %v)", err)
	}
}
