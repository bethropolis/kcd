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

const (
	muxVersionFrameWait = 10 * time.Second
	muxVersionListen    = 20 * time.Second
)

// TestHardwareMuxVersion waits for the phone's initial mux version frame,
// replies with one valid version frame, and observes the peer's response.
// It intentionally sends neither credit nor application data.
func TestHardwareMuxVersion(t *testing.T) {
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

	waitStarted := time.Now()
	versionBytes := make([]byte, 23)
	got := 0
	var firstByteAt time.Time
	for got < len(versionBytes) {
		if err := conn.SetReadDeadline(waitStarted.Add(muxVersionFrameWait)); err != nil {
			t.Fatalf("set version-frame read deadline: %v", err)
		}
		n, readErr := conn.Read(versionBytes[got:])
		if n > 0 && firstByteAt.IsZero() {
			firstByteAt = time.Now().UTC()
		}
		got += n
		if readErr != nil {
			t.Fatalf("waiting for phone version frame: received %d/23 bytes %s after %s: %v",
				got, hex.EncodeToString(versionBytes[:got]), time.Since(waitStarted).Round(time.Millisecond), readErr)
		}
	}
	if !bytes.Equal(versionBytes, muxVersionFrame()) {
		t.Fatalf("phone's first 23 bytes are not a valid version frame: %s (received after %s)",
			hex.EncodeToString(versionBytes), time.Since(waitStarted).Round(time.Millisecond))
	}
	t.Logf("phone version frame valid first_byte_at=%s elapsed_to_complete=%s bytes=%s",
		firstByteAt.Format(time.RFC3339Nano), time.Since(waitStarted).Round(time.Millisecond), hex.EncodeToString(versionBytes))

	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set version-frame write deadline: %v", err)
	}
	if err := writeHardwareFrame(conn, muxVersionFrame()); err != nil {
		t.Fatalf("write one version frame: %v", err)
	}
	t.Log("sent exactly one valid version frame; sent no credit or identity frame")

	listenStarted := time.Now()
	listenDeadline := listenStarted.Add(muxVersionListen)
	var pending []byte
	var total int
	var defaultCreditSeen bool
	var defaultCreditValue uint16
	buf := make([]byte, 4096)
	for {
		if err := conn.SetReadDeadline(listenDeadline); err != nil {
			t.Fatalf("set response read deadline: %v", err)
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
				payloadLen := int(binary.BigEndian.Uint16(pending[1:3]))
				frameLen := frameHeaderLen + payloadLen
				if len(pending) < frameLen {
					break
				}
				frame := pending[:frameLen]
				typeID := frame[0]
				channelBytes := frame[3:19]
				channel := fmt.Sprintf("%x-%x-%x-%x-%x", channelBytes[:4], channelBytes[4:6], channelBytes[6:8], channelBytes[8:10], channelBytes[10:16])
				payload := frame[frameHeaderLen:]
				t.Logf("frame at=%s type=%d length=%d uuid=%s payload=%s",
					at.Format(time.RFC3339Nano), typeID, payloadLen, channel, hex.EncodeToString(payload))
				if typeID == frameReadCredit && payloadLen == 2 && bytes.Equal(channelBytes, DefaultChannelID[:]) {
					defaultCreditSeen = true
					defaultCreditValue = binary.BigEndian.Uint16(payload)
					t.Logf("default-channel credit received value=%d", defaultCreditValue)
				}
				pending = append(pending[:0], pending[frameLen:]...)
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, os.ErrDeadlineExceeded) && !errors.Is(readErr, io.EOF) {
				t.Logf("response read ended early after %s: %v", time.Since(listenStarted).Round(time.Millisecond), readErr)
			} else {
				t.Logf("response window ended after %s: %v", time.Since(listenStarted).Round(time.Millisecond), readErr)
			}
			break
		}
	}
	if len(pending) != 0 {
		t.Logf("unparsed trailing bytes=%s", hex.EncodeToString(pending))
	}
	t.Logf("result response_bytes=%d default_channel_credit_received=%t credit_value=%d", total, defaultCreditSeen, defaultCreditValue)
}

func muxVersionFrame() []byte {
	frame := make([]byte, frameHeaderLen+4)
	frame[0] = frameProtocolVersion
	binary.BigEndian.PutUint16(frame[1:3], 4)
	copy(frame[frameHeaderLen:], []byte{0, 1, 0, 1})
	return frame
}

func writeHardwareFrame(conn io.Writer, frame []byte) error {
	for len(frame) > 0 {
		n, err := conn.Write(frame)
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("write returned zero bytes")
		}
		frame = frame[n:]
	}
	return nil
}
