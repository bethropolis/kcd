//go:build linux

package bluetooth

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

// socketPair returns a blocking Unix stream pair, matching the plain RFCOMM
// descriptor BlueZ hands over.
func socketPair(t *testing.T) (int, int) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("socketpair: %v", err)
	}
	// socketpair(2) is blocking by default; clear the flag explicitly so the
	// test still exercises the blocking path if the platform changes.
	if err := syscall.SetNonblock(fds[0], false); err != nil {
		t.Fatalf("set blocking: %v", err)
	}
	return fds[0], fds[1]
}

func TestNewFDConnEnablesDeadlines(t *testing.T) {
	local, peer := socketPair(t)
	defer syscall.Close(peer)

	conn := NewFDConn(uintptr(local), "AA:BB:CC:DD:EE:FF")
	if conn == nil {
		t.Fatal("NewFDConn returned nil for a valid socket")
	}
	defer conn.Close()

	if err := conn.SetReadDeadline(time.Now().Add(25 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline = %v, want nil", err)
	}
	buf := make([]byte, 1)
	_, err := conn.Read(buf)
	if err == nil {
		t.Fatal("Read returned nil, want timeout")
	}
	if errors.Is(err, os.ErrNoDeadline) {
		t.Fatalf("Read = %v, descriptor was not poller-backed", err)
	}
	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("Read = %v, want a timeout", err)
	}
}

func TestNewFDConnCloseUnblocksRead(t *testing.T) {
	local, peer := socketPair(t)
	defer syscall.Close(peer)

	conn := NewFDConn(uintptr(local), "AA:BB:CC:DD:EE:FF")
	if conn == nil {
		t.Fatal("NewFDConn returned nil for a valid socket")
	}

	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 1)
		_, err := conn.Read(buf)
		done <- err
	}()

	if err := conn.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Read returned nil after Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not unblock Read")
	}
}

func TestNewFDConnRejectsInvalidDescriptor(t *testing.T) {
	if conn := NewFDConn(^uintptr(0), "AA:BB:CC:DD:EE:FF"); conn != nil {
		conn.Close()
		t.Fatal("NewFDConn accepted an invalid descriptor")
	}
}

func TestFDConnRoundTrip(t *testing.T) {
	local, peer := socketPair(t)
	defer syscall.Close(peer)

	conn := NewFDConn(uintptr(local), "AA:BB:CC:DD:EE:FF")
	if conn == nil {
		t.Fatal("NewFDConn returned nil for a valid socket")
	}
	defer conn.Close()

	want := []byte("kcd")
	if _, err := conn.Write(want); err != nil {
		t.Fatalf("Write = %v", err)
	}
	got := make([]byte, len(want))
	if _, err := syscall.Read(peer, got); err != nil {
		t.Fatalf("peer read: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("peer read %q, want %q", got, want)
	}
}
