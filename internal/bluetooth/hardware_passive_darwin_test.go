//go:build darwin

package bluetooth

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

const passiveOpenListenDuration = 20 * time.Second

// TestHardwarePassiveOpen observes what the phone sends immediately after an
// RFCOMM open. It deliberately writes no bytes and does not construct a Mux.
func TestHardwarePassiveOpen(t *testing.T) {
	requireHardwareOptIn(t)
	address := hardwareAddress(t)
	t.Log(hardwareReminder())

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	session := openHardwareLifecycle(t)
	conn, err := session.dial(t, ctx, address)
	if err != nil {
		t.Fatalf("Dial %s: %v", address, err)
	}
	defer session.closeConnAndWait(t, conn, address)

	started := time.Now()
	deadline := started.Add(passiveOpenListenDuration)
	if err := conn.SetReadDeadline(deadline); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	var firstByteAt time.Time
	var prefix []byte
	buf := make([]byte, 4096)
	for {
		n, readErr := conn.Read(buf)
		if n > 0 {
			at := time.Now().UTC()
			if firstByteAt.IsZero() {
				firstByteAt = at
			}
			shown := n
			if shown > 32 {
				shown = 32
			}
			t.Logf("chunk at=%s length=%d first32=%s", at.Format(time.RFC3339Nano), n, hex.EncodeToString(buf[:shown]))
			if len(prefix) < 44 {
				keep := 44 - len(prefix)
				if keep > n {
					keep = n
				}
				prefix = append(prefix, buf[:keep]...)
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, os.ErrDeadlineExceeded) && !errors.Is(readErr, io.EOF) {
				t.Logf("read ended early after %s: %v", time.Since(started).Round(time.Millisecond), readErr)
			} else {
				t.Logf("passive read window ended after %s: %v", time.Since(started).Round(time.Millisecond), readErr)
			}
			break
		}
	}

	versionValid := validPassiveVersionFrame(prefix)
	creditFollows, credit := passiveCreditAfterVersion(prefix)
	first := "none"
	if !firstByteAt.IsZero() {
		first = firstByteAt.Format(time.RFC3339Nano)
	}
	t.Logf("result bytes_received=%t first_byte_at=%s version_frame_valid=%t credit_frame_follows=%t credit=%d captured_prefix_bytes=%d",
		len(prefix) > 0, first, versionValid, creditFollows, credit, len(prefix))
}

func validPassiveVersionFrame(p []byte) bool {
	if len(p) < 23 || p[0] != frameProtocolVersion || binary.BigEndian.Uint16(p[1:3]) != 4 {
		return false
	}
	if !bytes.Equal(p[3:19], make([]byte, 16)) {
		return false
	}
	return bytes.Equal(p[19:23], []byte{0, 1, 0, 1})
}

func passiveCreditAfterVersion(p []byte) (bool, uint16) {
	if !validPassiveVersionFrame(p) || len(p) < 44 {
		return false, 0
	}
	if p[23] != frameReadCredit || binary.BigEndian.Uint16(p[24:26]) != 2 {
		return false, 0
	}
	if !bytes.Equal(p[26:42], DefaultChannelID[:]) {
		return false, 0
	}
	return true, binary.BigEndian.Uint16(p[42:44])
}
