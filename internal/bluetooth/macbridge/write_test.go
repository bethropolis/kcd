package macbridge

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWriteRegistryCompleteRemovesEntry(t *testing.T) {
	registry := newWriteRegistry()
	req := newWriteRequest([]byte("payload"))
	id, ok := registry.add(req)
	if !ok {
		t.Fatal("add rejected a request")
	}
	if registry.len() != 1 {
		t.Fatalf("registry length = %d, want 1", registry.len())
	}
	if !registry.complete(id, 0) {
		t.Fatal("complete did not find the request")
	}
	if registry.len() != 0 {
		t.Fatalf("registry retained %d completed entries", registry.len())
	}
	if err := awaitWrite(req, nil, time.Now().Add(time.Second)); err != nil {
		t.Fatalf("awaitWrite = %v", err)
	}
	if registry.complete(id, 0) {
		t.Fatal("second completion found the discarded request")
	}
}

func TestWriteRegistryCompleteReportsStatus(t *testing.T) {
	registry := newWriteRegistry()
	req := newWriteRequest([]byte("payload"))
	id, _ := registry.add(req)
	registry.complete(id, 7)
	err := awaitWrite(req, nil, time.Now().Add(time.Second))
	if err == nil || !strings.Contains(err.Error(), "status 7") {
		t.Fatalf("awaitWrite = %v, want status 7 error", err)
	}
}

func TestWriteRegistryDropRetired(t *testing.T) {
	registry := newWriteRegistry()
	req := newWriteRequest([]byte("payload"))
	id, _ := registry.add(req)
	registry.retire(id)
	registry.dropRetired()
	if registry.complete(id, 0) {
		t.Fatal("dropRetired retained the request")
	}
}

func TestWriteRegistryDiscardRemovesEntry(t *testing.T) {
	registry := newWriteRegistry()
	req := newWriteRequest([]byte("payload"))
	id, ok := registry.add(req)
	if !ok {
		t.Fatal("add rejected a request")
	}
	registry.discard(id)
	if registry.len() != 0 {
		t.Fatalf("registry retained %d discarded entries", registry.len())
	}
	if registry.complete(id, 0) {
		t.Fatal("completion found a discarded request")
	}
}

func TestWriteRegistryCloseFailsPendingAndRejectsNew(t *testing.T) {
	registry := newWriteRegistry()
	first := newWriteRequest([]byte("one"))
	second := newWriteRequest([]byte("two"))
	firstID, _ := registry.add(first)
	secondID, _ := registry.add(second)
	registry.close(net.ErrClosed)

	if registry.len() != 0 {
		t.Fatalf("close retained %d entries", registry.len())
	}
	for name, req := range map[string]*writeRequest{"first": first, "second": second} {
		if err := awaitWrite(req, nil, time.Now().Add(time.Second)); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("%s awaitWrite = %v, want net.ErrClosed", name, err)
		}
	}
	if !registry.complete(firstID, 0) {
		t.Fatal("late completion did not release the retired first request")
	}
	if registry.complete(firstID, 0) {
		t.Fatal("retired request survived its completion")
	}
	if !registry.complete(secondID, 0) || registry.complete(secondID, 0) {
		t.Fatal("late completion did not release exactly one retired request")
	}
	if _, ok := registry.add(newWriteRequest([]byte("three"))); ok {
		t.Fatal("add succeeded after close")
	}
}

func TestWriteRegistryFailOneEntry(t *testing.T) {
	registry := newWriteRegistry()
	req := newWriteRequest([]byte("payload"))
	id, _ := registry.add(req)
	registry.fail(id, ErrBridgeClosed)
	if err := awaitWrite(req, nil, time.Now().Add(time.Second)); !errors.Is(err, ErrBridgeClosed) {
		t.Fatalf("awaitWrite = %v, want ErrBridgeClosed", err)
	}
	if registry.len() != 0 {
		t.Fatalf("fail retained %d entries", registry.len())
	}
}

func TestAwaitWriteTimeoutRetiresBuffer(t *testing.T) {
	registry := newWriteRegistry()
	req := newWriteRequest([]byte("payload"))
	id, _ := registry.add(req)
	err := awaitWrite(req, nil, time.Now().Add(10*time.Millisecond))
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("awaitWrite = %v, want deadline exceeded", err)
	}
	registry.retire(id)
	if registry.len() != 0 {
		t.Fatalf("timeout retained %d active entries", registry.len())
	}
	if !registry.complete(id, 0) {
		t.Fatal("late completion did not find the retired request")
	}
	if registry.complete(id, 0) {
		t.Fatal("retired request survived its completion")
	}
}

func TestAwaitWriteExpiredDeadline(t *testing.T) {
	req := newWriteRequest([]byte("payload"))
	err := awaitWrite(req, nil, time.Now().Add(-time.Second))
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("awaitWrite = %v, want deadline exceeded", err)
	}
}

func TestAwaitWriteCloseWakesWaiter(t *testing.T) {
	req := newWriteRequest([]byte("payload"))
	done := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- awaitWrite(req, done, time.Now().Add(time.Second))
	}()
	close(done)
	select {
	case err := <-result:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("awaitWrite = %v, want net.ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("awaitWrite did not wake on connection close")
	}
}
