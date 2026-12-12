//go:build darwin

package bluetooth

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/protocol"
)

// TestHardwareBridgeCloseWithoutDial is experiment (d) for the Mac-side
// new-Bridge hang: a Bridge that never dialed is closed, then a second Bridge
// dials. Passing isolates the hang to session channel teardown; failing
// implicates Bridge open/close itself (run loop, delegate).
func TestHardwareBridgeCloseWithoutDial(t *testing.T) {
	requireHardwareOptIn(t)
	if os.Getenv("KCD_BT_HW_LIFECYCLE") != "1" {
		t.Skip("set KCD_BT_HW_LIFECYCLE=1 to run the bridge lifecycle checks")
	}
	address := hardwareAddress(t)
	t.Log(hardwareReminder())

	first := openHardwareLifecycle(t)
	closeStarted := time.Now()
	first.closeBridge(t)
	t.Logf("first bridge closed without dialing close_elapsed=%s", time.Since(closeStarted).Round(time.Millisecond))

	second := openHardwareLifecycle(t)
	started := time.Now()
	err := repeatSession(t, second, address, false)
	t.Logf("second bridge dial elapsed=%s err=%v", time.Since(started).Round(time.Millisecond), err)
	if err != nil {
		t.Fatalf("dial after never-dialed bridge close: %v", err)
	}
}

// TestHardwareBridgeCloseWithoutDialSlow is experiment (d) with a pause
// between the closes: passing implicates asynchronous teardown still in
// flight when the second Bridge opens; failing means the state persists.
func TestHardwareBridgeCloseWithoutDialSlow(t *testing.T) {
	requireHardwareOptIn(t)
	if os.Getenv("KCD_BT_HW_LIFECYCLE") != "1" {
		t.Skip("set KCD_BT_HW_LIFECYCLE=1 to run the bridge lifecycle checks")
	}
	address := hardwareAddress(t)
	t.Log(hardwareReminder())

	first := openHardwareLifecycle(t)
	closeStarted := time.Now()
	first.closeBridge(t)
	t.Logf("first bridge closed without dialing close_elapsed=%s", time.Since(closeStarted).Round(time.Millisecond))
	time.Sleep(15 * time.Second)

	second := openHardwareLifecycle(t)
	started := time.Now()
	err := repeatSession(t, second, address, false)
	t.Logf("second bridge dial elapsed=%s err=%v", time.Since(started).Round(time.Millisecond), err)
	if err != nil {
		t.Fatalf("dial after slow never-dialed bridge close: %v", err)
	}
}

// TestHardwareBridgeCloseDialRetry pins the daemon-restart consequence of
// experiment (d): after an immediate reopen whose first dial hangs and is
// cancelled, does a second dial on the same new Bridge succeed? Passing means
// a restarted daemon self-heals on its reconnect retry without a radio cycle.
func TestHardwareBridgeCloseDialRetry(t *testing.T) {
	requireHardwareOptIn(t)
	if os.Getenv("KCD_BT_HW_LIFECYCLE") != "1" {
		t.Skip("set KCD_BT_HW_LIFECYCLE=1 to run the bridge lifecycle checks")
	}
	address := hardwareAddress(t)
	t.Log(hardwareReminder())

	first := openHardwareLifecycle(t)
	first.closeBridge(t)
	t.Log("first bridge closed without dialing")

	second := openHardwareLifecycle(t)
	for attempt := 1; attempt <= 3; attempt++ {
		started := time.Now()
		err := repeatSessionTimeout(t, second, address, false, 25*time.Second)
		t.Logf("attempt=%d elapsed=%s err=%v", attempt, time.Since(started).Round(time.Millisecond), err)
		if err == nil {
			t.Logf("self-healed on attempt %d", attempt)
			return
		}
	}
	t.Fatal("second bridge never dialed successfully within 3 attempts")
}

// TestHardwareBridgeCloseDialWaitRetry is experiment (e): after an immediate
// reopen whose first dial hangs and is cancelled, wait before dialling again
// on the same Bridge. Passing gives the daemon's reconnect backoff a spacing
// that self-heals a restart without a radio cycle.
func TestHardwareBridgeCloseDialWaitRetry(t *testing.T) {
	requireHardwareOptIn(t)
	if os.Getenv("KCD_BT_HW_LIFECYCLE") != "1" {
		t.Skip("set KCD_BT_HW_LIFECYCLE=1 to run the bridge lifecycle checks")
	}
	address := hardwareAddress(t)
	t.Log(hardwareReminder())

	first := openHardwareLifecycle(t)
	first.closeBridge(t)
	t.Log("first bridge closed without dialing")

	second := openHardwareLifecycle(t)
	started := time.Now()
	err := repeatSessionTimeout(t, second, address, false, 25*time.Second)
	t.Logf("attempt=1 elapsed=%s err=%v", time.Since(started).Round(time.Millisecond), err)
	if err == nil {
		t.Log("first dial succeeded; no wait needed")
		return
	}

	t.Log("waiting 20s before retry")
	time.Sleep(20 * time.Second)
	started = time.Now()
	err = repeatSessionTimeout(t, second, address, false, 60*time.Second)
	t.Logf("attempt=2-after-wait elapsed=%s err=%v", time.Since(started).Round(time.Millisecond), err)
	if err != nil {
		t.Fatalf("dial after wait on same bridge: %v", err)
	}
}

// TestHardwareTeardownBeforeDial is experiment (c) for the Mac-side hang: the
// device's baseband link is proactively closed before the first dial of a
// fresh Bridge. The result is logged either way; the dial is the measurement.
func TestHardwareTeardownBeforeDial(t *testing.T) {
	requireHardwareOptIn(t)
	if os.Getenv("KCD_BT_HW_LIFECYCLE") != "1" {
		t.Skip("set KCD_BT_HW_LIFECYCLE=1 to run the bridge lifecycle checks")
	}
	address := hardwareAddress(t)
	t.Log(hardwareReminder())

	lifecycle := openHardwareLifecycle(t)
	teardownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := lifecycle.bridge.TeardownAddress(teardownCtx, address); err != nil {
		t.Logf("teardown before dial: %v", err)
	} else {
		t.Log("teardown before dial: completed")
	}

	started := time.Now()
	err := repeatSession(t, lifecycle, address, false)
	t.Logf("dial after teardown elapsed=%s err=%v", time.Since(started).Round(time.Millisecond), err)
	if err != nil {
		t.Fatalf("dial after pre-dial teardown: %v", err)
	}
}

// TestHardwareHoldSession is the process-A half of experiment (b): it completes
// one identity exchange, keeps the link open, logs SESSION_HELD, and blocks
// until the process is killed (SIGKILL leaves the link to die with the
// process, unlike a clean Bridge.Close). Run it through
// run_bridge_lifecycle.sh, which kills it and then dials from process B.
func TestHardwareHoldSession(t *testing.T) {
	requireHardwareOptIn(t)
	if os.Getenv("KCD_BT_HW_HOLD") != "1" {
		t.Skip("set KCD_BT_HW_HOLD=1 to hold a hardware session open")
	}
	address := hardwareAddress(t)
	t.Log(hardwareReminder())

	lifecycle := openHardwareLifecycle(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn, err := lifecycle.dial(t, ctx, address)
	if err != nil {
		t.Fatalf("hold session dial: %v", err)
	}
	mux := NewMux(conn)
	stream := mux.DefaultChannel()
	if stream == nil {
		t.Fatal("mux default channel unavailable")
	}
	stream.SetWriteDeadline(time.Now().Add(10 * time.Second))
	identity := hardwareIdentity(t, "kcd bt hold")
	writeErr := protocol.WritePacket(stream, identity)
	protocol.ReleasePacket(identity)
	if writeErr != nil {
		t.Fatalf("hold session write identity: %v", writeErr)
	}
	stream.SetReadDeadline(time.Now().Add(20 * time.Second))
	peer, err := protocol.ReadPacketBounded(bufio.NewReader(stream), protocol.MaxIdentityPacketSize)
	if err != nil {
		t.Fatalf("hold session read peer packet: %v", err)
	}
	t.Logf("hold session peer packet type=%s (payload redacted)", peer.Type)
	protocol.ReleasePacket(peer)

	// Let the phone finish its identity parse, then hold the link open so
	// the kill in experiment (b) lands on a live session, not a closing one.
	time.Sleep(hardwareSettle)
	fmt.Fprintln(os.Stdout, "SESSION_HELD")
	<-make(chan struct{})
}
