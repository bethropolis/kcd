//go:build darwin

package bluetooth

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/protocol"
)

// TestHardwareRepeatSessions answers whether repeated sessions run without a
// Mac radio cycle inside one process: (a) one Bridge, (b) a new Bridge per
// iteration, and optionally (c) a proactive baseband teardown after each
// session. It is opt-in because it takes minutes and drives the radio.
func TestHardwareRepeatSessions(t *testing.T) {
	requireHardwareOptIn(t)
	if os.Getenv("KCD_BT_HW_REPEAT") != "1" {
		t.Skip("set KCD_BT_HW_REPEAT=1 to run the repeat-session hardware checks")
	}
	address := hardwareAddress(t)
	t.Log(hardwareReminder())
	count := 5
	if raw := os.Getenv("KCD_BT_HW_REPEAT_COUNT"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			count = parsed
		}
	}
	// The gap lets the phone's server settle between sessions, matching the
	// acceptance procedure in docs/plans/macos-bluetooth-sdp-cache.md.
	const gap = 10 * time.Second

	run := func(t *testing.T, newBridgePerIteration, teardown bool) {
		var lifecycle *hardwareLifecycle
		if !newBridgePerIteration {
			lifecycle = openHardwareLifecycle(t)
		}
		for i := 0; i < count; i++ {
			if i > 0 {
				time.Sleep(gap)
			}
			if newBridgePerIteration {
				lifecycle = openHardwareLifecycle(t)
			}
			started := time.Now()
			err := repeatSession(t, lifecycle, address, teardown)
			t.Logf("repeat iteration=%d elapsed=%s err=%v",
				i+1, time.Since(started).Round(time.Millisecond), err)
			if err != nil {
				t.Errorf("iteration %d: %v", i+1, err)
			}
			if newBridgePerIteration {
				lifecycle.closeBridge(t)
			}
		}
	}

	t.Run("single bridge", func(t *testing.T) { run(t, false, false) })
	t.Run("new bridge per iteration", func(t *testing.T) { run(t, true, false) })
	if os.Getenv("KCD_BT_HW_POWERCYCLE") == "1" {
		t.Run("power cycle", func(t *testing.T) { runPowerCycles(t, address, count) })
	}
	if os.Getenv("KCD_BT_HW_TEARDOWN") == "1" {
		t.Run("proactive teardown", func(t *testing.T) { run(t, false, true) })
	}
}

// repeatSession performs one full identity exchange and closes it cleanly. It
// logs only stages and packet types, never payloads.
func repeatSession(t *testing.T, lifecycle *hardwareLifecycle, address string, teardown bool) error {
	t.Helper()
	return repeatSessionTimeout(t, lifecycle, address, teardown, 60*time.Second)
}

func repeatSessionTimeout(t *testing.T, lifecycle *hardwareLifecycle, address string, teardown bool, timeout time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	conn, err := lifecycle.dial(t, ctx, address)
	if err != nil {
		return err
	}
	mux := NewMux(conn)
	stream := mux.DefaultChannel()
	if stream == nil {
		mux.Close()
		_ = conn.Close()
		return fmt.Errorf("mux default channel unavailable")
	}

	stream.SetWriteDeadline(time.Now().Add(10 * time.Second))
	identity := hardwareIdentity(t, "kcd bt repeat")
	writeErr := protocol.WritePacket(stream, identity)
	protocol.ReleasePacket(identity)
	if writeErr != nil {
		mux.Close()
		_ = conn.Close()
		return fmt.Errorf("write identity: %w", writeErr)
	}
	t.Log("identity write completed")

	stream.SetReadDeadline(time.Now().Add(20 * time.Second))
	peer, err := protocol.ReadPacketBounded(bufio.NewReader(stream), protocol.MaxIdentityPacketSize)
	if err != nil {
		mux.Close()
		_ = conn.Close()
		return fmt.Errorf("read peer packet: %w", err)
	}
	t.Logf("peer packet type=%s (payload redacted)", peer.Type)
	protocol.ReleasePacket(peer)

	// Android reads our identity on its server thread after sending its own.
	// Closing first aborts that handshake ("JSON input:" empty) and ends the
	// phone's accept loop until it restarts, so later sessions get no mux
	// version frame. Let the phone finish before tearing the link down.
	time.Sleep(hardwareSettle)

	mux.Close()
	lifecycle.closeConnAndWait(t, conn, address)
	if teardown {
		teardownCtx, cancelTeardown := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancelTeardown()
		if err := lifecycle.bridge.TeardownAddress(teardownCtx, address); err != nil {
			t.Logf("proactive teardown: %v", err)
		}
	}
	return nil
}

// hardwareSettle is how long a hardware session stays open after the identity
// exchange so the phone's server thread can finish processing it.
const hardwareSettle = 3 * time.Second

// runPowerCycles holds one Bridge across Mac radio power cycles and checks that
// it recovers without a restart. blueutil is the external power switch; the
// phone's KDE Connect must be running. Dial errors right after power-on are
// logged and retried by the test (not by the product) for up to a minute.
func runPowerCycles(t *testing.T, address string, cycles int) {
	t.Helper()
	if _, err := exec.LookPath("blueutil"); err != nil {
		t.Skip("blueutil is required for the power-cycle check")
	}
	lifecycle := openHardwareLifecycle(t)
	if err := repeatSession(t, lifecycle, address, false); err != nil {
		t.Fatalf("baseline session: %v", err)
	}
	for i := 1; i <= cycles; i++ {
		time.Sleep(10 * time.Second)
		for _, state := range []string{"0", "1"} {
			if out, err := exec.CommandContext(context.Background(), "blueutil", "--power", state).CombinedOutput(); err != nil {
				t.Fatalf("blueutil --power %s: %v %s", state, err, out)
			}
			time.Sleep(3 * time.Second)
		}
		deadline := time.Now().Add(60 * time.Second)
		var err error
		attempts := 0
		for {
			attempts++
			err = repeatSessionTimeout(t, lifecycle, address, false, 25*time.Second)
			if err == nil || time.Now().After(deadline) {
				break
			}
			time.Sleep(4 * time.Second)
		}
		t.Logf("power cycle=%d attempts=%d err=%v", i, attempts, err)
		if err != nil {
			t.Errorf("cycle %d: no session after power-on: %v", i, err)
		}
	}
}
