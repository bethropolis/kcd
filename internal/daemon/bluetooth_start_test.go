package daemon

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
)

type fakeBluetoothManager struct {
	registerErr error
	status      bluetooth.Status
	statusErr   error
	available   bool

	handler     func(bool)
	linkHandler func(*bluetooth.Link)

	registerCalls atomic.Int32
	closeCalls    atomic.Int32
	connectCalls  atomic.Int32

	connectStarted chan struct{}
}

func (f *fakeBluetoothManager) SetHandler(handler func(*bluetooth.Link)) {
	f.linkHandler = handler
}

func (f *fakeBluetoothManager) SetAvailabilityHandler(handler func(bool)) {
	f.handler = handler
}

func (f *fakeBluetoothManager) Register(context.Context) error {
	f.registerCalls.Add(1)
	if f.registerErr != nil {
		return f.registerErr
	}
	f.available = true
	if f.handler != nil {
		f.handler(true)
	}
	return nil
}

func (f *fakeBluetoothManager) Available() bool { return f.available }

func (f *fakeBluetoothManager) Connect(ctx context.Context, _ string) (*bluetooth.Link, error) {
	f.connectCalls.Add(1)
	if f.connectStarted != nil {
		select {
		case f.connectStarted <- struct{}{}:
		default:
		}
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (f *fakeBluetoothManager) Status(context.Context) (bluetooth.Status, error) {
	return f.status, f.statusErr
}

func (f *fakeBluetoothManager) Close() error {
	f.closeCalls.Add(1)
	f.available = false
	return nil
}

func TestStartBluetoothRetainsManagerOnRegisterFailure(t *testing.T) {
	fake := &fakeBluetoothManager{registerErr: errors.New("register failed")}
	original := newBluetoothManager
	newBluetoothManager = func(string, time.Duration, time.Duration, log.Logger, bool) (bluetoothManager, error) {
		return fake, nil
	}
	t.Cleanup(func() { newBluetoothManager = original })

	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	env := &transportEnv{
		cfg:     cfg,
		logger:  log.Nop(),
		plugins: plugin.NewRegistry(log.Nop()),
		devices: device.NewRegistry(nil),
	}

	if err := startBluetooth(context.Background(), env, ""); err == nil {
		t.Fatal("startBluetooth returned nil after Register failed")
	}
	if env.bluetooth == nil {
		t.Fatal("startBluetooth discarded the manager after Register failed")
	}
	if env.bluetoothIdentity == nil {
		t.Fatal("startBluetooth did not keep the Bluetooth identity")
	}
	if got := fake.registerCalls.Load(); got != 1 {
		t.Fatalf("register calls = %d, want 1", got)
	}
	if got := fake.closeCalls.Load(); got != 0 {
		t.Fatalf("manager closed %d times, want 0; the deferred Close owns teardown", got)
	}
	if fake.handler == nil {
		t.Fatal("availability handler was not installed")
	}
	fake.handler(true)
}

func TestStartBluetoothReconnectsIsIdempotent(t *testing.T) {
	logger := log.Nop()
	path := t.TempDir() + "/devices.json"
	if err := device.SaveDevices(path, []device.DeviceInfo{{
		ID: "bt-offline", Name: "BT Phone", Type: "phone",
		State: device.StatePaired, Transport: "bluetooth",
		BluetoothAddress: "AA:BB:CC:DD:EE:01",
	}}); err != nil {
		t.Fatal(err)
	}
	reg := device.NewRegistry(nil)
	if err := reg.Load(path, logger); err != nil {
		t.Fatal(err)
	}

	fake := &fakeBluetoothManager{
		available:      true,
		connectStarted: make(chan struct{}, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	env := &transportEnv{
		bluetooth: fake,
		devices:   reg,
		cfg:       config.Defaults(),
		logger:    logger,
	}

	env.StartBluetoothReconnects(ctx)
	env.StartBluetoothReconnects(ctx)

	select {
	case <-fake.connectStarted:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("Bluetooth reconnect did not start")
	}
	select {
	case <-fake.connectStarted:
		cancel()
		t.Fatal("a second StartBluetoothReconnects call started another dial")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	if got := fake.connectCalls.Load(); got != 1 {
		t.Fatalf("connect calls = %d, want 1", got)
	}
}
