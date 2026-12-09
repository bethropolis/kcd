//go:build darwin

package macbridge

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

// TestHardwareBridge is opt-in because it needs a real Mac Bluetooth
// controller, a paired phone, and the TCC Bluetooth permission. It never runs
// in CI; set KCD_BT_HW=1 (optionally KCD_BT_HW_ADDRESS=AA:BB:CC:DD:EE:FF) to
// exercise the native path on hardware.
func TestHardwareBridge(t *testing.T) {
	if os.Getenv("KCD_BT_HW") != "1" {
		t.Skip("set KCD_BT_HW=1 to run native IOBluetooth hardware checks")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := Probe(ctx); err != nil {
		t.Fatalf("Probe: %v", err)
	}
	bridge, err := Open(log.Nop(), nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := bridge.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	powered, err := bridge.PowerState(ctx)
	if err != nil {
		t.Fatalf("PowerState: %v", err)
	}
	if !powered {
		t.Fatal("controller is not powered on")
	}
	if _, err := bridge.PairedDevices(ctx); err != nil {
		t.Fatalf("PairedDevices: %v", err)
	}

	address := os.Getenv("KCD_BT_HW_ADDRESS")
	if address == "" {
		t.Log("KCD_BT_HW_ADDRESS not set; skipping the RFCOMM dial")
		return
	}
	conn, err := bridge.Dial(ctx, address)
	if err != nil {
		t.Fatalf("Dial %s: %v", address, err)
	}
	defer conn.Close()
	if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("SetWriteDeadline: %v", err)
	}
	payload := []byte("KCD-BT-PROBE\n")
	if n, err := conn.Write(payload); err != nil || n != len(payload) {
		t.Fatalf("raw write = %d, %v", n, err)
	}
	t.Logf("raw write completed: %q", payload)

	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	t.Logf("raw read = %d bytes, err=%v, data=% x", n, err, buf[:n])
	if err != nil {
		t.Fatalf("raw read after write: %v (no channel-data callback reached the bridge)", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close dialed connection: %v", err)
	}
}
