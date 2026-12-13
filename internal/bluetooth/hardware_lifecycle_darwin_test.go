//go:build darwin

package bluetooth

import (
	"bufio"
	"context"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth/macbridge"
	"github.com/bethropolis/kcd/internal/log"
)

const hardwareCloseCallbackWait = 3 * time.Second

type hardwareLifecycle struct {
	bridge    *macbridge.Bridge
	callbacks *hardwareCallbackCapture

	closeOnce sync.Once
}

func openHardwareLifecycle(t *testing.T) *hardwareLifecycle {
	t.Helper()
	capture, err := startHardwareCallbackCapture()
	if err != nil {
		t.Fatalf("capture macbridge callbacks: %v", err)
	}
	bridgeLogger := log.Nop()
	if os.Getenv("KCD_BT_HW_DEBUG") == "1" {
		// Stage logs (SDP, L2CAP, RFCOMM open) attribute a hung Dial.
		if debugLogger, err := log.New("debug"); err == nil {
			bridgeLogger = debugLogger
		}
	}
	bridge, err := macbridge.Open(bridgeLogger, nil)
	if err != nil {
		capture.stop(t)
		t.Fatalf("open bridge: %v", err)
	}
	lifecycle := &hardwareLifecycle{bridge: bridge, callbacks: capture}
	t.Cleanup(func() { lifecycle.closeBridge(t) })
	return lifecycle
}

func (h *hardwareLifecycle) logDeviceConnected(t *testing.T, address, stage string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	devices, err := h.bridge.PairedDevices(ctx)
	if err != nil {
		t.Logf("device isConnected stage=%s address=%s unavailable: %v", stage, address, err)
		return
	}
	canonical, normalizeErr := NormalizeAddress(address)
	if normalizeErr != nil {
		t.Logf("device isConnected stage=%s address=%s invalid: %v", stage, address, normalizeErr)
		return
	}
	for _, device := range devices {
		if device.Address == canonical {
			t.Logf("device isConnected stage=%s address=%s value=%t", stage, canonical, device.Connected)
			return
		}
	}
	t.Logf("device isConnected stage=%s address=%s unavailable: paired device not found", stage, canonical)
}

func (h *hardwareLifecycle) dial(t *testing.T, ctx context.Context, address string) (net.Conn, error) {
	t.Helper()
	h.logDeviceConnected(t, address, "immediately_before_dial")
	started := time.Now().UTC()
	conn, err := h.bridge.Dial(ctx, address)
	if err != nil {
		t.Logf("Dial failed address=%s started_at=%s failed_at=%s elapsed=%s error=%v",
			address, started.Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano), time.Since(started).Round(time.Millisecond), err)
		h.logDeviceConnected(t, address, "immediately_after_dial_failure")
		return nil, err
	}
	t.Logf("Dial succeeded address=%s started_at=%s elapsed=%s",
		address, started.Format(time.RFC3339Nano), time.Since(started).Round(time.Millisecond))
	return conn, nil
}

func (h *hardwareLifecycle) closeConnAndWait(t *testing.T, conn interface{ Close() error }, address string) bool {
	t.Helper()
	for {
		select {
		case <-h.callbacks.closed:
			continue
		default:
			goto drained
		}
	}
drained:
	if err := conn.Close(); err != nil {
		t.Errorf("close RFCOMM connection: %v", err)
	}
	fired := h.callbacks.waitClosed(hardwareCloseCallbackWait)
	h.logDeviceConnected(t, address, "after_close")
	t.Logf("RFCOMM close callback fired=%t wait=%s", fired, hardwareCloseCallbackWait)
	return fired
}

func (h *hardwareLifecycle) closeBridge(t *testing.T) {
	t.Helper()
	h.closeOnce.Do(func() {
		if err := h.bridge.Close(); err != nil {
			t.Errorf("close bridge: %v", err)
		}
		h.callbacks.stop(t)
	})
}

type hardwareCallbackCapture struct {
	oldStderr *os.File
	readPipe  *os.File
	writePipe *os.File
	done      chan struct{}
	closed    chan struct{}
	mu        sync.Mutex
	lines     []string
}

func startHardwareCallbackCapture() (*hardwareCallbackCapture, error) {
	macbridge.EnableStderrDiagnostics()
	readPipe, writePipe, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	capture := &hardwareCallbackCapture{
		oldStderr: os.Stderr,
		readPipe:  readPipe,
		writePipe: writePipe,
		done:      make(chan struct{}),
		closed:    make(chan struct{}, 16),
	}
	os.Stderr = writePipe
	go func() {
		defer close(capture.done)
		scanner := bufio.NewScanner(readPipe)
		for scanner.Scan() {
			line := scanner.Text()
			capture.mu.Lock()
			capture.lines = append(capture.lines, line)
			capture.mu.Unlock()
			if strings.Contains(line, "callback name=cbChannelClosed ") {
				select {
				case capture.closed <- struct{}{}:
				default:
				}
			}
		}
	}()
	return capture, nil
}

func (c *hardwareCallbackCapture) waitClosed(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-c.closed:
		return true
	case <-timer.C:
		return false
	}
}

func (c *hardwareCallbackCapture) stop(t *testing.T) {
	t.Helper()
	c.oldStderr, os.Stderr = os.Stderr, c.oldStderr
	_ = c.writePipe.Close()
	<-c.done
	_ = c.readPipe.Close()
	c.mu.Lock()
	lines := append([]string(nil), c.lines...)
	c.mu.Unlock()
	for _, line := range lines {
		t.Logf("native: %s", line)
	}
}

func hardwareAddress(t *testing.T) string {
	t.Helper()
	address, err := NormalizeAddress(os.Getenv("KCD_BT_HW_ADDRESS"))
	if err != nil {
		t.Fatalf("KCD_BT_HW_ADDRESS: %v", err)
	}
	return address
}

func requireHardwareOptIn(t *testing.T) {
	t.Helper()
	if os.Getenv("KCD_BT_HW") != "1" {
		t.Skip("set KCD_BT_HW=1 to run native IOBluetooth hardware checks")
	}
	if os.Getenv("KCD_BT_HW_ADDRESS") == "" {
		t.Skip("set KCD_BT_HW_ADDRESS to the paired phone address")
	}
}

func hardwareReminder() string {
	return "clean slate before this run: phone Bluetooth off/on; force-stop KDE Connect; Mac Bluetooth off/on"
}
