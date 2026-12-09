//go:build darwin

package macbridge

import (
	"context"
	"encoding/hex"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

// TestHardwareAbortedExchange is a deliberate fault test. It completes the
// mux version preamble, sends no read credit, and closes the RFCOMM channel.
func TestHardwareAbortedExchange(t *testing.T) {
	if os.Getenv("KCD_BT_HW") != "1" {
		t.Skip("set KCD_BT_HW=1 to run native IOBluetooth hardware checks")
	}
	if os.Getenv("KCD_BT_HW_ADDRESS") == "" {
		t.Skip("set KCD_BT_HW_ADDRESS to the paired phone address")
	}
	address, err := CanonicalToDarwin(os.Getenv("KCD_BT_HW_ADDRESS"), FormatColon)
	if err != nil {
		t.Fatalf("KCD_BT_HW_ADDRESS: %v", err)
	}
	t.Log("DELIBERATE FAULT TEST: send version reply only, omit credit, then close the RFCOMM channel")
	t.Logf("hardware attempt started_at=%s; save a bluetoothd stream and align this UTC time with phone logcat/HCI snoop",
		time.Now().UTC().Format(time.RFC3339Nano))

	capture, err := startConnectFirstCapture()
	if err != nil {
		t.Fatalf("capture callback diagnostics: %v", err)
	}
	bridge, err := Open(log.Nop(), nil)
	if err != nil {
		capture.stop(t)
		t.Fatalf("open bridge: %v", err)
	}
	var conn net.Conn
	t.Cleanup(func() {
		if conn != nil {
			_ = conn.Close()
		}
		if err := bridge.Close(); err != nil {
			t.Errorf("close bridge: %v", err)
		}
		capture.stop(t)
	})

	logHardwareConnected(t, bridge, address, "immediately_before_dial")
	dialStarted := time.Now().UTC()
	dialCtx, cancelDial := context.WithTimeout(context.Background(), 60*time.Second)
	conn, err = bridge.Dial(dialCtx, address)
	cancelDial()
	if err != nil {
		t.Logf("Dial failed started_at=%s failed_at=%s elapsed=%s error=%v", dialStarted.Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano), time.Since(dialStarted).Round(time.Millisecond), err)
		logHardwareConnected(t, bridge, address, "immediately_after_dial_failure")
		t.Fatalf("Dial for deliberate fault test: %v", err)
	}
	defer func() {
		_ = conn.Close()
		closed := capture.waitClosed(3 * time.Second)
		logHardwareConnected(t, bridge, address, "after_aborted_exchange_close")
		t.Logf("deliberate fault RFCOMM close callback fired=%t wait_limit=3s (wait completed before bridge.Close)", closed)
		conn = nil
	}()

	version := make([]byte, 23)
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set phone version deadline: %v", err)
	}
	if _, err := io.ReadFull(conn, version); err != nil {
		t.Fatalf("fault not injected: phone version read received=%s: %v", hex.EncodeToString(version), err)
	}
	want := hardwareVersionFrame()
	if !equalHardwareBytes(version, want) {
		t.Fatalf("fault not injected: invalid phone version frame=%s", hex.EncodeToString(version))
	}
	t.Logf("deliberate fault received valid phone version at=%s", time.Now().UTC().Format(time.RFC3339Nano))
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set version reply deadline: %v", err)
	}
	if err := writeHardwareAll(conn, want); err != nil {
		t.Fatalf("write version reply for deliberate fault: %v", err)
	}
	t.Logf("deliberate fault sent version reply only at=%s; no credit frame will be sent", time.Now().UTC().Format(time.RFC3339Nano))
}
