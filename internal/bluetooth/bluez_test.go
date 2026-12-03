package bluetooth

import (
	"errors"
	"testing"
	"time"
)

func TestAlreadyConnectedError(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{errors.New("org.bluez.Error.AlreadyExists: Already Exists"), true},
		{errors.New("br-connection-already-connected"), true},
		{errors.New("org.bluez.Error.Failed: br-connection-already-connected"), true},
		{errors.New("org.bluez.Error.Failed: page timeout"), false},
		{nil, false},
	}
	for _, test := range tests {
		if got := alreadyConnectedError(test.err); got != test.want {
			t.Errorf("alreadyConnectedError(%v) = %v, want %v", test.err, got, test.want)
		}
	}
}

func TestAcquireConnectLockRemovesIdleEntry(t *testing.T) {
	m := &Manager{connectLocks: make(map[string]*connectLockEntry)}
	const address = "AA:BB:CC:DD:EE:FF"

	release := m.acquireConnectLock(address)
	if got := len(m.connectLocks); got != 1 {
		t.Fatalf("connectLocks length while held = %d, want 1", got)
	}
	release()
	if got := len(m.connectLocks); got != 0 {
		t.Fatalf("connectLocks length after release = %d, want 0", got)
	}
}

func TestAcquireConnectLockSerializesWaiters(t *testing.T) {
	m := &Manager{connectLocks: make(map[string]*connectLockEntry)}
	const address = "AA:BB:CC:DD:EE:FF"

	releaseFirst := m.acquireConnectLock(address)
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		close(started)
		release := m.acquireConnectLock(address)
		release()
		close(done)
	}()
	<-started

	select {
	case <-done:
		t.Fatal("second caller acquired the lock while the first held it")
	case <-time.After(20 * time.Millisecond):
	}

	releaseFirst()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("second caller did not acquire after the first released")
	}
	if got := len(m.connectLocks); got != 0 {
		t.Fatalf("connectLocks length after both callers finished = %d, want 0", got)
	}
}
