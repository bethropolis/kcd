//go:build linux

package bluetooth

import (
	"errors"
	"testing"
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
