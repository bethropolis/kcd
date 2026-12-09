//go:build darwin

package macbridge

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/ebitengine/purego/objc"
)

const (
	hardwareMuxHeaderLen         = 19
	hardwareMuxVersionType  byte = 0
	hardwareMuxCreditType   byte = 3
	hardwareMuxListenWindow      = 20 * time.Second
)

var hardwareDefaultChannel = [16]byte{0xa0, 0xd0, 0xaa, 0xf4, 0x10, 0x72, 0x4d, 0x81, 0xaa, 0x35, 0x90, 0x2a, 0x95, 0x4b, 0x12, 0x66}

// TestHardwareConnectFirst first establishes the Bluetooth baseband link with
// IOBluetoothDevice.openConnection, then runs the version/credit wire exchange.
func TestHardwareConnectFirst(t *testing.T) {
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
	t.Log("clean slate before this run: phone Bluetooth off/on; force-stop KDE Connect; Mac Bluetooth off/on")
	t.Logf("hardware attempt started_at=%s; match this timestamp against bluetoothd log stream, phone logcat, and HCI snoop",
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
	var closeWaitDone bool
	t.Cleanup(func() {
		if conn != nil {
			_ = conn.Close()
		}
		if err := bridge.Close(); err != nil {
			t.Errorf("close bridge: %v", err)
		}
		if conn != nil {
			t.Logf("RFCOMM close callback fired=%t (waited before bridge.Close=%t)", capture.waitClosed(0), closeWaitDone)
		}
		capture.stop(t)
	})

	logHardwareConnected(t, bridge, address, "before_openConnection")
	var device objc.ID
	var connectStatus int32
	var deviceLookupErr error
	connectStarted := time.Now()
	// BluetoothHCIPageTimeout uses 0.625 ms slots. 16,000 slots bound the
	// synchronous baseband create-connection request to 10 seconds; the queue
	// wait has two seconds of scheduling/return overhead.
	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 12*time.Second)
	postErr := bridge.loop.PostWait(connectCtx, func() {
		device, deviceLookupErr = bridge.api.deviceWithAddress(address)
		if deviceLookupErr != nil {
			connectStatus = -1
			return
		}
		// Verified in the macOS 27.2 SDK IOBluetoothDevice.h:622. A nil target
		// makes this overload synchronous; 16,000 HCI slots are 10 seconds.
		connectStatus = bridge.api.cache.sendInt32(device,
			"openConnection:withPageTimeout:authenticationRequired:", objc.ID(0), uint16(16000), int8(0))
	})
	cancelConnect()
	t.Logf("openConnection selector=openConnection:withPageTimeout:authenticationRequired: SDK=MacOSX27.2.sdk/System/Library/Frameworks/IOBluetooth.framework/Headers/objc/IOBluetoothDevice.h:622 timeout=10s(nil target; 16000 HCI slots) IOReturn=%d elapsed=%s queue_error=%v lookup_error=%v",
		connectStatus, time.Since(connectStarted).Round(time.Millisecond), postErr, deviceLookupErr)
	if postErr != nil {
		t.Fatalf("openConnection did not complete within 10 s: %v", postErr)
	}
	logHardwareConnected(t, bridge, address, "after_openConnection")

	logHardwareConnected(t, bridge, address, "immediately_before_dial")
	dialStarted := time.Now().UTC()
	t.Logf("RFCOMM Dial started_at=%s", dialStarted.Format(time.RFC3339Nano))
	dialCtx, cancelDial := context.WithTimeout(context.Background(), 60*time.Second)
	conn, err = bridge.Dial(dialCtx, address)
	cancelDial()
	if err != nil {
		t.Logf("RFCOMM Dial failed_at=%s elapsed=%s error=%v", time.Now().UTC().Format(time.RFC3339Nano), time.Since(dialStarted).Round(time.Millisecond), err)
		logHardwareConnected(t, bridge, address, "immediately_after_dial_failure")
		t.Fatalf("Dial after openConnection: %v", err)
	}
	defer func() {
		_ = conn.Close()
		closeWaitDone = capture.waitClosed(3 * time.Second)
		logHardwareConnected(t, bridge, address, "after_conn_close")
		t.Logf("RFCOMM close callback fired=%t wait_limit=3s", closeWaitDone)
		conn = nil
	}()

	deadline := time.Now().Add(10 * time.Second)
	phoneVersion := make([]byte, 23)
	if err := conn.SetReadDeadline(deadline); err != nil {
		t.Fatalf("set phone-version deadline: %v", err)
	}
	if _, err := io.ReadFull(conn, phoneVersion); err != nil {
		t.Fatalf("read phone version received=%s: %v", hex.EncodeToString(phoneVersion), err)
	}
	wantVersion := hardwareVersionFrame()
	if !equalHardwareBytes(phoneVersion, wantVersion) {
		t.Fatalf("invalid phone version frame: %s", hex.EncodeToString(phoneVersion))
	}
	t.Logf("received valid phone version at=%s bytes=%s", time.Now().UTC().Format(time.RFC3339Nano), hex.EncodeToString(phoneVersion))
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set mux write deadline: %v", err)
	}
	if err := writeHardwareAll(conn, wantVersion); err != nil {
		t.Fatalf("write version frame: %v", err)
	}
	credit := make([]byte, hardwareMuxHeaderLen+2)
	credit[0] = hardwareMuxCreditType
	binary.BigEndian.PutUint16(credit[1:3], 2)
	copy(credit[3:hardwareMuxHeaderLen], hardwareDefaultChannel[:])
	binary.BigEndian.PutUint16(credit[hardwareMuxHeaderLen:], 4096)
	if err := writeHardwareAll(conn, credit); err != nil {
		t.Fatalf("write 4096 credit frame: %v", err)
	}
	t.Log("wrote one valid version frame and one default-channel credit frame value=4096")
	listenHardwareMux(t, conn)
}

func logHardwareConnected(t *testing.T, bridge *Bridge, address, stage string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	devices, err := bridge.PairedDevices(ctx)
	if err != nil {
		t.Logf("device isConnected stage=%s unavailable: %v", stage, err)
		return
	}
	for _, device := range devices {
		if device.Address == address {
			t.Logf("device isConnected stage=%s value=%t", stage, device.Connected)
			return
		}
	}
	t.Logf("device isConnected stage=%s unavailable: paired device not found", stage)
}

func listenHardwareMux(t *testing.T, conn net.Conn) {
	t.Helper()
	deadline := time.Now().Add(hardwareMuxListenWindow)
	buf := make([]byte, 4096)
	var pending []byte
	var received int
	for {
		if err := conn.SetReadDeadline(deadline); err != nil {
			t.Fatalf("set mux listen deadline: %v", err)
		}
		n, err := conn.Read(buf)
		if n > 0 {
			at := time.Now().UTC()
			shown := n
			if shown > 32 {
				shown = 32
			}
			received += n
			t.Logf("chunk at=%s length=%d first32=%s", at.Format(time.RFC3339Nano), n, hex.EncodeToString(buf[:shown]))
			pending = append(pending, buf[:n]...)
			for len(pending) >= hardwareMuxHeaderLen {
				payloadLen := int(binary.BigEndian.Uint16(pending[1:3]))
				frameLen := hardwareMuxHeaderLen + payloadLen
				if len(pending) < frameLen {
					break
				}
				frame := pending[:frameLen]
				uuid := hex.EncodeToString(frame[3:hardwareMuxHeaderLen])
				payload := frame[hardwareMuxHeaderLen:]
				payloadShown := len(payload)
				if payloadShown > 32 {
					payloadShown = 32
				}
				t.Logf("frame at=%s type=%d length=%d uuid=%s payload_length=%d payload_prefix=%s truncated=%t",
					at.Format(time.RFC3339Nano), frame[0], payloadLen, uuid, len(payload), hex.EncodeToString(payload[:payloadShown]), payloadShown < len(payload))
				pending = append(pending[:0], pending[frameLen:]...)
			}
		}
		if err != nil {
			if err == os.ErrDeadlineExceeded || strings.Contains(err.Error(), "deadline exceeded") {
				t.Logf("mux listen ended at=%s received_bytes=%d window=%s", time.Now().UTC().Format(time.RFC3339Nano), received, hardwareMuxListenWindow)
			} else {
				t.Logf("mux read ended at=%s received_bytes=%d error=%v", time.Now().UTC().Format(time.RFC3339Nano), received, err)
			}
			break
		}
	}
	if len(pending) != 0 {
		t.Logf("incomplete trailing mux frame bytes=%s", hex.EncodeToString(pending))
	}
}

func hardwareVersionFrame() []byte {
	frame := make([]byte, hardwareMuxHeaderLen+4)
	frame[0] = hardwareMuxVersionType
	binary.BigEndian.PutUint16(frame[1:3], 4)
	frame[hardwareMuxHeaderLen+1] = 1
	frame[hardwareMuxHeaderLen+3] = 1
	return frame
}

func writeHardwareAll(conn net.Conn, data []byte) error {
	for len(data) > 0 {
		n, err := conn.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func equalHardwareBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type connectFirstCapture struct {
	oldStderr *os.File
	readPipe  *os.File
	writePipe *os.File
	done      chan struct{}
	closed    chan struct{}
}

func startConnectFirstCapture() (*connectFirstCapture, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	c := &connectFirstCapture{oldStderr: os.Stderr, readPipe: r, writePipe: w, done: make(chan struct{}), closed: make(chan struct{}, 8)}
	os.Stderr = w
	go func() {
		defer close(c.done)
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Fprintf(c.oldStderr, "native: %s\n", line)
			if strings.Contains(line, "callback name=cbChannelClosed ") {
				select {
				case c.closed <- struct{}{}:
				default:
				}
			}
		}
	}()
	return c, nil
}

func (c *connectFirstCapture) waitClosed(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-c.closed:
		return true
	case <-timer.C:
		return false
	}
}

func (c *connectFirstCapture) stop(t *testing.T) {
	t.Helper()
	os.Stderr = c.oldStderr
	_ = c.writePipe.Close()
	<-c.done
	_ = c.readPipe.Close()
}
