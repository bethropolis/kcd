package sftp

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
)

func TestBeginMountCoalescesConcurrentMounts(t *testing.T) {
	p := NewSftpPlugin(config.SFTPConfig{}, nil, log.Nop())
	var starts atomic.Int32
	release := make(chan struct{})
	start := func() (string, error) {
		starts.Add(1)
		<-release
		return "/Volumes/phone", nil
	}

	// Joining is sequential here, so every caller deterministically shares
	// the first mount rather than racing to become its starter.
	calls := make([]*mountCall, 3)
	for i := range calls {
		calls[i] = p.beginMount("device-1", start)
	}
	if calls[1] != calls[0] || calls[2] != calls[0] {
		t.Fatal("concurrent mounts did not coalesce onto one call")
	}

	close(release)
	for i, call := range calls {
		select {
		case <-call.done:
		case <-time.After(2 * time.Second):
			t.Fatalf("mount call %d did not complete", i)
		}
		if call.err != nil {
			t.Fatal(call.err)
		}
		if call.path != "/Volumes/phone" {
			t.Fatalf("call %d path = %q", i, call.path)
		}
	}
	if got := starts.Load(); got != 1 {
		t.Fatalf("mount started %d times, want exactly 1", got)
	}

	// A later, non-overlapping mount runs again. The completed call deletes
	// itself from the in-flight map after closing done, so wait for that
	// cleanup before starting the next mount.
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		_, inFlight := p.mounts["device-1"]
		p.mu.Unlock()
		if !inFlight {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("completed mount call was not cleared")
		}
		time.Sleep(5 * time.Millisecond)
	}
	path, err := p.mountOnce(context.Background(), "device-1", start)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/Volumes/phone" {
		t.Fatalf("path = %q", path)
	}
	if got := starts.Load(); got != 2 {
		t.Fatalf("sequential mount started %d times total, want 2", got)
	}
}

// The coalesced mount must run on a context detached from the first
// caller: cancelling that caller returns its own wait error but neither
// aborts the mount nor fails the second waiter.
func TestMountWithBodyFirstCallerCancelDoesNotAbortMount(t *testing.T) {
	dir := t.TempDir()
	useFakeMountTable(t, "proc /proc proc rw 0 0\n")
	p := newTestPlugin(t, dir)
	p.cfg.Backend = "sshfs"

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	ctxCancelled := make(chan bool, 1)
	p.runSSHFS = func(ctx context.Context, _ []string, _, mp, _ string) error {
		entered <- struct{}{}
		<-release
		ctxCancelled <- ctx.Err() != nil
		useFakeMountTable(t, "phone:/storage/emulated/0 "+mp+" fuse.sshfs rw 0 0\n")
		return nil
	}

	dev := device.NewDevice("dev1", "Phone", "phone", log.Nop())
	dev.SetState(device.StatePaired)
	body := SftpBody{IP: "192.168.1.42", Port: "1776", User: "u0_a123", Password: "x", Path: "/storage/emulated/0"}

	ctx1, cancel1 := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := p.mountWithBodyNamed(ctx1, dev, body, "", false)
		first <- err
	}()
	<-entered

	second := make(chan string, 1)
	go func() {
		path, err := p.mountWithBodyNamed(context.Background(), dev, body, "", false)
		if err != nil {
			second <- "error: " + err.Error()
			return
		}
		second <- path
	}()

	cancel1()
	select {
	case err := <-first:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first caller error = %v, want context canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first caller did not return after cancellation")
	}

	close(release)
	select {
	case path := <-second:
		want := filepath.Join(dir, "kcd-sftp-dev1")
		if path != want {
			t.Fatalf("second caller path = %q, want %q", path, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second caller did not complete")
	}
	select {
	case cancelled := <-ctxCancelled:
		if cancelled {
			t.Fatal("mount context was cancelled by first caller")
		}
	default:
		t.Fatal("runner never reported its context state")
	}
}

func TestMountOnceCallerContextExpiryDoesNotCancelMount(t *testing.T) {
	p := NewSftpPlugin(config.SFTPConfig{}, nil, log.Nop())
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	start := func() (string, error) {
		started <- struct{}{}
		<-release
		return "/Volumes/phone", nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.mountOnce(ctx, "device-1", start)
		done <- err
	}()

	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter error = %v, want context canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not return after cancellation")
	}

	close(release)
	// The shared mount completes in the background and is cleared, so the
	// next caller starts a fresh mount instead of joining a stale call.
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		_, inFlight := p.mounts["device-1"]
		p.mu.Unlock()
		if !inFlight {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("completed mount call was not cleared")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
