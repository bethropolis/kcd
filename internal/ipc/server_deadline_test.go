package ipc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/testutil"
)

func TestWriteWithDeadlineTimesOutOnStalledPeer(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		errCh <- writeWithDeadline(server, []byte("hello\n"), 50*time.Millisecond)
	}()
	select {
	case err := <-errCh:
		var netErr net.Error
		if !errors.As(err, &netErr) || !netErr.Timeout() {
			t.Fatalf("write err = %v, want timeout", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("writeWithDeadline did not return")
	}
}

func TestKeepAliveInFlightCap(t *testing.T) {
	logger := log.NewTest(t)
	release := make(chan struct{})
	var running, peak atomic.Int32
	handler := NewHandler(nil, nil, nil)
	handler.Register("slow_test", func(Request) Response {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-release
		running.Add(-1)
		return Response{OK: true}
	})

	sock := testutil.ShortTempDir(t) + "/cap.sock"
	srv := NewServer(sock, handler, logger)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Listen(ctx) }()
	t.Cleanup(cancel)
	waitForSocket(t, sock)

	conn, err := (&net.Dialer{}).DialContext(context.Background(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	rd := bufio.NewReader(conn)
	if _, err := conn.Write([]byte("{\"cmd\":\"hello\",\"payload\":{\"keepAlive\":true}}\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := rd.ReadBytes('\n'); err != nil {
		t.Fatalf("read hello response: %v", err)
	}

	const total = 20
	for i := 0; i < total; i++ {
		if _, err := fmt.Fprintf(conn, "{\"cmd\":\"slow_test\",\"id\":%d}\n", i); err != nil {
			t.Fatal(err)
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	for running.Load() < maxIPCInFlightPerConn {
		if time.Now().After(deadline) {
			t.Fatalf("only %d in flight, want cap %d reached", running.Load(), maxIPCInFlightPerConn)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Give any incorrectly admitted extra workers a chance to register.
	time.Sleep(100 * time.Millisecond)
	if got := peak.Load(); got > maxIPCInFlightPerConn {
		t.Fatalf("peak in-flight = %d, want <= %d", got, maxIPCInFlightPerConn)
	}

	close(release)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < total; i++ {
		if _, err := rd.ReadBytes('\n'); err != nil {
			t.Fatalf("read pipelined response %d: %v", i, err)
		}
	}
}
