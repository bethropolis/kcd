//go:build linux

package bluetooth

import (
	"context"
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

// Release must schedule re-registration itself, not depend solely on the
// owner watcher: a watcher that never starts (transient match failure)
// would otherwise strand Bluetooth until a daemon restart.
func TestProfileReleaseSchedulesReregister(t *testing.T) {
	reg := &fakeRegistrar{registerCh: make(chan struct{}, 8)}
	m := newTestManager(reg)
	defer m.Close()

	if err := m.Register(context.Background()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	select {
	case <-reg.registerCh:
	default:
	}
	if !m.Available() {
		t.Fatal("manager not available after Register")
	}
	prof := m.profile
	if prof == nil {
		t.Fatal("manager has no profile after Register")
	}

	prof.Release()

	select {
	case <-reg.registerCh:
	case <-time.After(2 * time.Second):
		t.Fatal("Release did not schedule a re-registration attempt")
	}

	// The retry loop cannot complete while the owner is absent; when the
	// watcher reports the owner back, the same loop must register.
	reg.mu.Lock()
	changes := reg.changes
	reg.mu.Unlock()
	if changes == nil {
		t.Fatal("fake platform has no owner-change channel")
	}
	changes <- true

	deadline := time.Now().Add(2 * time.Second)
	for !m.Available() {
		if time.Now().After(deadline) {
			t.Fatal("manager did not become available after owner returned")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestProfileReleaseMarksUnavailable(t *testing.T) {
	m := &Manager{
		links:     make(map[string]*Link),
		pending:   make(map[string]chan *Link),
		available: true,
		done:      make(chan struct{}),
	}
	p := &profile{manager: m}
	p.Release()
	if m.Available() {
		t.Fatal("manager still reports available after profile release")
	}
}
