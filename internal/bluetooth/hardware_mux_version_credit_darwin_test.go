//go:build darwin

package bluetooth

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"
)

const muxVersionCreditListen = 20 * time.Second

// TestHardwareMuxVersionCredit sends the minimal mux setup needed to authorize
// up to 4096 bytes from the peer: one version frame and one default-channel
// credit frame. It sends no identity packet itself.
func TestHardwareMuxVersionCredit(t *testing.T) {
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

	readStarted := time.Now()
	deadline := readStarted.Add(10 * time.Second)
	version := make([]byte, 23)
	got := 0
	var firstByteAt time.Time
	for got < len(version) {
		if err := conn.SetReadDeadline(deadline); err != nil {
			t.Fatalf("set version-frame deadline: %v", err)
		}
		n, readErr := conn.Read(version[got:])
		if n > 0 && firstByteAt.IsZero() {
			firstByteAt = time.Now().UTC()
		}
		got += n
		if readErr != nil && got < len(version) {
			t.Fatalf("phone version frame: received %d/23 bytes %s after %s: %v",
				got, hex.EncodeToString(version[:got]), time.Since(readStarted).Round(time.Millisecond), readErr)
		}
	}
	if !bytes.Equal(version, muxVersionFrame()) {
		t.Fatalf("phone's first 23 bytes are not a valid version frame: %s (elapsed=%s)",
			hex.EncodeToString(version), time.Since(readStarted).Round(time.Millisecond))
	}
	t.Logf("received valid phone version first_byte_at=%s elapsed=%s bytes=%s",
		firstByteAt.Format(time.RFC3339Nano), time.Since(readStarted).Round(time.Millisecond), hex.EncodeToString(version))

	versionReply := muxVersionFrame()
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set version write deadline: %v", err)
	}
	if err := writeHardwareFrame(conn, versionReply); err != nil {
		t.Fatalf("write one version frame: %v", err)
	}
	t.Log("wrote one valid version frame")

	creditFrame := make([]byte, frameHeaderLen+2)
	creditFrame[0] = frameReadCredit
	binary.BigEndian.PutUint16(creditFrame[1:3], 2)
	copy(creditFrame[3:19], DefaultChannelID[:])
	binary.BigEndian.PutUint16(creditFrame[19:21], 4096)
	if err := writeHardwareFrame(conn, creditFrame); err != nil {
		t.Fatalf("write one default-channel credit frame: %v", err)
	}
	t.Logf("wrote one default-channel credit frame value=4096 bytes=%s", hex.EncodeToString(creditFrame))

	listenStarted := time.Now()
	listenDeadline := listenStarted.Add(muxVersionCreditListen)
	var pending []byte
	total := 0
	frameCount := 0
	var receivedTypes []byte
	buf := make([]byte, 4096)
	for {
		if err := conn.SetReadDeadline(listenDeadline); err != nil {
			t.Fatalf("set response deadline: %v", err)
		}
		n, readErr := conn.Read(buf)
		if n > 0 {
			at := time.Now().UTC()
			total += n
			shown := n
			if shown > 32 {
				shown = 32
			}
			t.Logf("chunk at=%s length=%d first32=%s", at.Format(time.RFC3339Nano), n, hex.EncodeToString(buf[:shown]))
			pending = append(pending, buf[:n]...)
			for len(pending) >= frameHeaderLen {
				payloadLength := int(binary.BigEndian.Uint16(pending[1:3]))
				frameLength := frameHeaderLen + payloadLength
				if len(pending) < frameLength {
					break
				}
				frame := pending[:frameLength]
				frameType := frame[0]
				channelBytes := frame[3:19]
				channel := fmt.Sprintf("%x-%x-%x-%x-%x", channelBytes[:4], channelBytes[4:6], channelBytes[6:8], channelBytes[8:10], channelBytes[10:16])
				frameCount++
				receivedTypes = append(receivedTypes, frameType)
				t.Logf("frame at=%s type=%d length=%d uuid=%s",
					at.Format(time.RFC3339Nano), frameType, payloadLength, channel)
				if frameType == frameReadCredit && payloadLength == 2 {
					credit := binary.BigEndian.Uint16(frame[frameHeaderLen:])
					t.Logf("frame read-credit value=%d", credit)
				}
				pending = append(pending[:0], pending[frameLength:]...)
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, os.ErrDeadlineExceeded) && !errors.Is(readErr, io.EOF) {
				t.Logf("read ended early after %s: %v", time.Since(listenStarted).Round(time.Millisecond), readErr)
			} else {
				t.Logf("listen window ended after %s: %v", time.Since(listenStarted).Round(time.Millisecond), readErr)
			}
			break
		}
	}
	if len(pending) > 0 {
		t.Logf("incomplete trailing frame bytes=%d", len(pending))
	}
	t.Logf("result response_bytes=%d decoded_frames=%d frame_types=%v elapsed=%s",
		total, frameCount, receivedTypes, time.Since(listenStarted).Round(time.Millisecond))
}
