//go:build darwin

package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth/macbridge"
	"github.com/bethropolis/kcd/internal/log"
)

type fakeMacBridge struct {
	mu sync.Mutex

	powered     bool
	powerErr    error
	dialConn    net.Conn
	dialErr     error
	dialBlock   <-chan struct{}
	incomingErr error
	paired      []macbridge.PairedDevice
	pairedErr   error

	closed          bool
	enableIncoming  int
	disableIncoming int
	done            chan struct{}
}

func (f *fakeMacBridge) PowerState(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.powered, f.powerErr
}

func (f *fakeMacBridge) PairedDevices(context.Context) ([]macbridge.PairedDevice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.paired, f.pairedErr
}

func (f *fakeMacBridge) WatchPower(ctx context.Context) (<-chan macbridge.PowerEvent, func(), error) {
	f.mu.Lock()
	powered := f.powered
	powerErr := f.powerErr
	done := f.done
	f.mu.Unlock()
	if powerErr != nil {
		return nil, nil, powerErr
	}
	if done == nil {
		done = make(chan struct{})
	}
	initial := macbridge.PowerEvent{Kind: macbridge.PowerUp, Reason: "power"}
	if !powered {
		initial.Kind = macbridge.PowerDown
	}
	events := make(chan macbridge.PowerEvent, 2)
	cancelled := make(chan struct{})
	var once sync.Once
	cancel := func() { once.Do(func() { close(cancelled) }) }
	go func() {
		defer close(events)
		select {
		case events <- initial:
		case <-ctx.Done():
			return
		case <-cancelled:
			return
		}
		select {
		case <-ctx.Done():
		case <-cancelled:
		case <-done:
			select {
			case events <- macbridge.PowerEvent{Kind: macbridge.PowerDown, Reason: "bridge"}:
			case <-cancelled:
			}
		}
	}()
	return events, cancel, nil
}

func (f *fakeMacBridge) LinkOwned(string) bool { return false }

func (f *fakeMacBridge) Done() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.done == nil {
		f.done = make(chan struct{})
	}
	return f.done
}

func (f *fakeMacBridge) Dial(ctx context.Context, _ string) (net.Conn, error) {
	f.mu.Lock()
	block := f.dialBlock
	conn := f.dialConn
	err := f.dialErr
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return conn, err
}

func (f *fakeMacBridge) EnableIncoming(context.Context) error {
	f.mu.Lock()
	f.enableIncoming++
	f.mu.Unlock()
	return f.incomingErr
}

func (f *fakeMacBridge) DisableIncoming(context.Context) error {
	f.mu.Lock()
	f.disableIncoming++
	f.mu.Unlock()
	return nil
}

func (f *fakeMacBridge) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func newFakeDarwinPlatform(bridge *fakeMacBridge) (*darwinPlatform, *[]net.Conn) {
	bridge.mu.Lock()
	if bridge.done == nil {
		bridge.done = make(chan struct{})
	}
	bridge.mu.Unlock()
	delivered := make([]net.Conn, 0, 1)
	platform := &darwinPlatform{
		bridge: bridge,
		logger: log.Nop(),
		deliver: func(_ string, raw net.Conn, _ bool) {
			delivered = append(delivered, raw)
		},
	}
	return platform, &delivered
}

func TestDarwinPlatformRegisterOutgoingOnly(t *testing.T) {
	bridge := &fakeMacBridge{powered: true}
	platform, _ := newFakeDarwinPlatform(bridge)
	if err := platform.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !platform.state.Registered() {
		t.Fatal("platform did not register")
	}
	if platform.state.Incoming() {
		t.Fatal("platform published incoming without native evidence")
	}
	if bridge.enableIncoming != 0 {
		t.Fatal("platform called EnableIncoming without native evidence")
	}
	if err := platform.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDarwinPlatformRegisterPoweredOff(t *testing.T) {
	platform, _ := newFakeDarwinPlatform(&fakeMacBridge{powered: false})
	err := platform.Register(context.Background())
	if !errors.Is(err, macbridge.ErrNotPowerOn) {
		t.Fatalf("Register = %v, want ErrNotPowerOn", err)
	}
	if platform.state.Registered() {
		t.Fatal("platform registered with the controller off")
	}
}

func TestDarwinPlatformDialDelivers(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	bridge := &fakeMacBridge{powered: true, dialConn: left}
	platform, delivered := newFakeDarwinPlatform(bridge)
	if err := platform.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := platform.Dial(context.Background(), "AA:BB:CC:DD:EE:FF"); err != nil {
		t.Fatal(err)
	}
	if len(*delivered) != 1 {
		t.Fatalf("delivered %d connections, want 1", len(*delivered))
	}
}

func TestDarwinPlatformDialNeverDeliversAfterCancel(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	bridge := &fakeMacBridge{powered: true, dialConn: left}
	platform, delivered := newFakeDarwinPlatform(bridge)
	if err := platform.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := platform.Dial(ctx, "AA:BB:CC:DD:EE:FF"); err == nil {
		t.Fatal("Dial succeeded with a canceled context")
	}
	if len(*delivered) != 0 {
		t.Fatalf("delivered %d connections after cancellation", len(*delivered))
	}
	_ = right.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := right.Read(make([]byte, 1)); err == nil {
		t.Fatal("canceled dial did not close the raw connection")
	}
}

func TestDarwinPlatformWatchOwnerEmitsInitialState(t *testing.T) {
	platform, _ := newFakeDarwinPlatform(&fakeMacBridge{powered: true})
	ctx, cancel := context.WithCancel(context.Background())
	changes, stop, err := platform.WatchOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case powered := <-changes:
		if !powered {
			t.Fatal("WatchOwner reported a powered-off controller")
		}
	case <-time.After(time.Second):
		t.Fatal("WatchOwner did not emit the initial state")
	}
	stop()
	stop()
	cancel()
	select {
	case _, ok := <-changes:
		if ok {
			t.Fatal("WatchOwner emitted an unexpected transition")
		}
	case <-time.After(time.Second):
		t.Fatal("WatchOwner did not close after cancel")
	}
}

func TestDarwinPlatformUnregisterAndClose(t *testing.T) {
	bridge := &fakeMacBridge{powered: true}
	platform, _ := newFakeDarwinPlatform(bridge)
	if err := platform.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := platform.Unregister(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := platform.Unregister(context.Background()); err != nil {
		t.Fatal(err)
	}
	if platform.state.Registered() {
		t.Fatal("platform still registered after Unregister")
	}
	if err := platform.Close(); err != nil {
		t.Fatal(err)
	}
	if !bridge.closed {
		t.Fatal("platform did not close the bridge")
	}
}

func TestDarwinPlatformBridgeOpenClassification(t *testing.T) {
	original := openMacBridge
	t.Cleanup(func() { openMacBridge = original })

	tests := []struct {
		name            string
		err             error
		wantUnsupported bool
	}{
		{
			name:            "missing framework",
			err:             fmt.Errorf("%w: load IOBluetooth", macbridge.ErrFrameworkUnavailable),
			wantUnsupported: true,
		},
		{
			name: "delegate encoding",
			err:  fmt.Errorf("%w: delegate class", macbridge.ErrCallbackUnavailable),
		},
		{
			name: "already open",
			err:  errors.New("macbridge: another bridge is already open"),
		},
		{
			name: "run loop",
			err:  errors.New("macbridge: CFRunLoopSourceCreate failed"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			openMacBridge = func(log.Logger, func(string, net.Conn, bool)) (*macbridge.Bridge, error) {
				return nil, tt.err
			}
			_, err := newPlatform("", log.Nop(), func(string, net.Conn, bool) {})
			if err == nil {
				t.Fatal("newPlatform succeeded")
			}
			if got := errors.Is(err, ErrUnsupported); got != tt.wantUnsupported {
				t.Fatalf("errors.Is(ErrUnsupported) = %v, want %v (%v)", got, tt.wantUnsupported, err)
			}
		})
	}
}

func TestDarwinPlatformStatus(t *testing.T) {
	bridge := &fakeMacBridge{
		powered: true,
		paired: []macbridge.PairedDevice{{
			Address:   "aa-bb-cc-dd-ee-ff",
			Name:      "Pixel",
			Paired:    true,
			Connected: true,
		}},
	}
	platform, _ := newFakeDarwinPlatform(bridge)
	status, err := platform.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.PowerOn {
		t.Fatal("status reports the controller off")
	}
	if len(status.Devices) != 1 {
		t.Fatalf("status devices = %d, want 1", len(status.Devices))
	}
	device := status.Devices[0]
	if device.Address != "AA:BB:CC:DD:EE:FF" || device.Name != "Pixel" || !device.Paired || !device.Connected {
		t.Fatalf("status device = %+v, want normalized bonded Pixel", device)
	}
}

func TestDarwinPlatformDialAfterClose(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	bridge := &fakeMacBridge{powered: true, dialConn: left}
	platform, delivered := newFakeDarwinPlatform(bridge)
	if err := platform.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := platform.Close(); err != nil {
		t.Fatal(err)
	}
	if err := platform.Dial(context.Background(), "AA:BB:CC:DD:EE:FF"); err == nil {
		t.Fatal("Dial succeeded after Close")
	}
	if len(*delivered) != 0 {
		t.Fatalf("delivered %d connections after Close", len(*delivered))
	}
}

func TestDarwinPlatformWatchOwnerReportsBridgeFailure(t *testing.T) {
	bridge := &fakeMacBridge{powered: true}
	platform, _ := newFakeDarwinPlatform(bridge)
	ctx := context.Background()
	changes, stop, err := platform.WatchOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	select {
	case powered := <-changes:
		if !powered {
			t.Fatal("WatchOwner did not emit the initial powered state")
		}
	case <-time.After(time.Second):
		t.Fatal("WatchOwner did not emit the initial state")
	}
	close(bridge.done)
	select {
	case powered, ok := <-changes:
		if !ok {
			t.Fatal("WatchOwner closed without reporting bridge loss")
		}
		if powered {
			t.Fatal("WatchOwner reported a live bridge after its run loop stopped")
		}
	case <-time.After(time.Second):
		t.Fatal("WatchOwner did not report bridge failure")
	}
}
