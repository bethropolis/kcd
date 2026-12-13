//go:build darwin

package bluetooth

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

const (
	passiveRepeatCount = 5
	passiveRepeatPause = 5 * time.Second
	passiveRepeatRead  = 20 * time.Second
)

// TestHardwarePassiveRepeat repeats the no-write receive observation to check
// whether the phone's initial version frame arrives consistently across opens.
func TestHardwarePassiveRepeat(t *testing.T) {
	requireHardwareOptIn(t)
	address := hardwareAddress(t)
	t.Log(hardwareReminder())
	session := openHardwareLifecycle(t)

	successCount := 0
	for run := 1; run <= passiveRepeatCount; run++ {
		result := passiveRepeatOnce(t, session, address)
		if result.bytesReceived && result.versionValid {
			successCount++
		}
		firstByte := "none"
		if result.firstByteAfter > 0 {
			firstByte = result.firstByteAfter.Round(time.Millisecond).String()
		}
		t.Logf("passive run=%d/%d bytes_received=%t first_byte_after=%s version_frame_valid=%t closed_callback_fired=%t error=%q",
			run, passiveRepeatCount, result.bytesReceived, firstByte, result.versionValid, result.closedCallback, result.err)
		if run != passiveRepeatCount {
			time.Sleep(passiveRepeatPause)
		}
	}
	t.Logf("passive repeat summary successful_version_frames=%d total_runs=%d", successCount, passiveRepeatCount)
}

type passiveRepeatResult struct {
	bytesReceived  bool
	firstByteAfter time.Duration
	versionValid   bool
	closedCallback bool
	err            string
}

func passiveRepeatOnce(t *testing.T, session *hardwareLifecycle, address string) (result passiveRepeatResult) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := session.dial(t, ctx, address)
	if err != nil {
		result.err = err.Error()
		return result
	}
	defer func() { result.closedCallback = session.closeConnAndWait(t, conn, address) }()

	started := time.Now()
	deadline := started.Add(passiveRepeatRead)
	if err := conn.SetReadDeadline(deadline); err != nil {
		result.err = "set read deadline: " + err.Error()
		return result
	}
	var prefix []byte
	buf := make([]byte, 4096)
	for {
		n, readErr := conn.Read(buf)
		if n > 0 {
			if !result.bytesReceived {
				result.bytesReceived = true
				result.firstByteAfter = time.Since(started)
			}
			shown := n
			if shown > 32 {
				shown = 32
			}
			t.Logf("passive run chunk at=%s length=%d first32=%s",
				time.Now().UTC().Format(time.RFC3339Nano), n, hex.EncodeToString(buf[:shown]))
			if len(prefix) < 23 {
				keep := 23 - len(prefix)
				if keep > n {
					keep = n
				}
				prefix = append(prefix, buf[:keep]...)
				if len(prefix) == 23 {
					result.versionValid = validPassiveVersionFrame(prefix)
				}
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, os.ErrDeadlineExceeded) && !errors.Is(readErr, io.EOF) {
				result.err = readErr.Error()
			}
			break
		}
	}
	return result
}
