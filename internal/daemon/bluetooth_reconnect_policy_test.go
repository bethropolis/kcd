package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/transport"
)

// reconnectPolicyFake fails every Connect immediately with a fixed error so
// the reconnect loop's reaction to a dial class is observable from call
// counts alone.
type reconnectPolicyFake struct {
	err error

	calls    atomic.Int32
	called   chan struct{}
	avail    bool
	register atomic.Int32
}

func (f *reconnectPolicyFake) SetHandler(func(*bluetooth.Link))  {}
func (f *reconnectPolicyFake) SetAvailabilityHandler(func(bool)) {}
func (f *reconnectPolicyFake) Available() bool                   { return f.avail }
func (f *reconnectPolicyFake) Status(context.Context) (bluetooth.Status, error) {
	return bluetooth.Status{}, nil
}
func (f *reconnectPolicyFake) Close() error { return nil }
func (f *reconnectPolicyFake) Register(context.Context) error {
	f.register.Add(1)
	return nil
}
func (f *reconnectPolicyFake) Connect(context.Context, string) (*bluetooth.Link, error) {
	f.calls.Add(1)
	select {
	case f.called <- struct{}{}:
	default:
	}
	return nil, f.err
}

func reconnectPolicyEnv(t *testing.T, fake *reconnectPolicyFake, logger log.Logger) (*transportEnv, *device.Device) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "devices.json")
	if err := device.SaveDevices(path, []device.DeviceInfo{{
		ID: "bt-offline", Name: "BT Phone", Type: "phone",
		State: device.StatePaired, Transport: string(transport.KindBluetooth),
		BluetoothAddress: "AA:BB:CC:DD:EE:01",
	}}); err != nil {
		t.Fatal(err)
	}
	reg := device.NewRegistry(nil)
	if err := reg.Load(path, log.Nop()); err != nil {
		t.Fatal(err)
	}
	dev, _ := reg.Get("bt-offline")

	cfg := config.Defaults()
	cfg.Reconnect.SightingDriven = false
	cfg.Reconnect.InitialBackoff = "1ms"
	cfg.Reconnect.MaxBackoff = "5ms"

	env := &transportEnv{
		bluetooth: fake,
		devices:   reg,
		cfg:       cfg,
		logger:    logger,
	}
	return env, dev
}

func stubClassify(t *testing.T, action bluetooth.DialAction) {
	t.Helper()
	orig := classifyBluetoothDialError
	classifyBluetoothDialError = func(error) bluetooth.DialAction { return action }
	t.Cleanup(func() { classifyBluetoothDialError = orig })
}

// waitForCalls blocks until the fake saw n dials, without sleeping.
func waitForCalls(t *testing.T, fake *reconnectPolicyFake, n int32) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for fake.calls.Load() < n {
		select {
		case <-fake.called:
		case <-deadline:
			t.Fatalf("connect calls = %d, want at least %d", fake.calls.Load(), n)
		}
	}
}

func TestReconnectWaitAvailableExitsWithoutRetry(t *testing.T) {
	stubClassify(t, bluetooth.DialActionWaitAvailable)
	fake := &reconnectPolicyFake{
		err:    errors.New("device is not paired"),
		called: make(chan struct{}, 8),
		avail:  true,
	}
	env, dev := reconnectPolicyEnv(t, fake, log.Nop())
	if !dev.TryReconnect() {
		t.Fatal("device did not enter reconnecting state")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		env.ReconnectBluetoothWithBackoff(context.Background(), dev)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reconnect loop did not return after a wait-available failure")
	}
	if got := fake.calls.Load(); got != 1 {
		t.Fatalf("connect calls = %d, want 1 (no retry until availability)", got)
	}
	if got := dev.ReconnectAttempt(); got != 0 {
		t.Errorf("persisted reconnect attempt = %d, want 0 (backoff not consumed)", got)
	}
	// The deferred ReconnectDone must free the device so the availability
	// handler's StartBluetoothReconnects can restart the loop.
	if !dev.TryReconnect() {
		t.Error("device still marked reconnecting after loop exit; availability restart would be suppressed")
	}
	dev.ReconnectDone()
}

func TestReconnectRetryActionsKeepDialling(t *testing.T) {
	tests := []struct {
		name   string
		action bluetooth.DialAction
		err    error
	}{
		{
			name:   "transient",
			action: bluetooth.DialActionRetryTransient,
			err:    errors.New("boom"),
		},
		{
			name:   "link refresh",
			action: bluetooth.DialActionRetryLinkRefresh,
			err:    errors.New("link opened by another client"),
		},
		{
			name:   "ambiguous service",
			action: bluetooth.DialActionRetryAmbiguousService,
			err:    errors.New("sdp: multiple matching services with different channels: channel 5 (handle 0x00010001), channel 9 (handle 0x00010002)"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubClassify(t, tc.action)
			logger, snapshot := log.Observe()
			fake := &reconnectPolicyFake{err: tc.err, called: make(chan struct{}, 64), avail: true}
			env, dev := reconnectPolicyEnv(t, fake, logger)
			if !dev.TryReconnect() {
				t.Fatal("device did not enter reconnecting state")
			}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				defer close(done)
				env.ReconnectBluetoothWithBackoff(ctx, dev)
			}()

			waitForCalls(t, fake, 3)
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("reconnect loop did not exit on context cancel")
			}
			if tc.action == bluetooth.DialActionRetryAmbiguousService {
				joined := strings.Join(snapshot(), "\n")
				if !strings.Contains(joined, "channel 5") || !strings.Contains(joined, "channel 9") {
					t.Errorf("logs do not name both ambiguous channels:\n%s", joined)
				}
			}
		})
	}
}
