package daemon

import (
	"context"
	"crypto/tls"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
)

// parkedOpts returns reconnect options whose timer never fires during the
// test, so any dial must come from an explicit sighting poke.
func parkedOpts() *config.Config {
	opts := config.Defaults()
	opts.Reconnect.SightingDriven = true
	opts.Reconnect.InitialBackoff = "1h"
	opts.Reconnect.MaxBackoff = "5m"
	opts.Reconnect.FallbackMax = "1h"
	opts.Reconnect.StaleAfter = "24h"
	return opts
}

func parkedDevice(t *testing.T, id string) *device.Device {
	t.Helper()
	dev := device.NewDevice(id, "Phone", "phone", log.Nop())
	dev.SetState(device.StatePaired)
	dev.SetLastSeen(time.Now())
	if !dev.TryReconnect() {
		t.Fatal("TryReconnect must succeed for a fresh device")
	}
	return dev
}

// acceptCounter listens on loopback and counts inbound dials, closing each
// immediately so the dial side fails fast.
type acceptCounter struct {
	ln    net.Listener
	count atomic.Int32
}

func newAcceptCounter(t *testing.T) *acceptCounter {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ac := &acceptCounter{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			ac.count.Add(1)
			c.Close()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ac
}

func (ac *acceptCounter) port() int {
	return ac.ln.Addr().(*net.TCPAddr).Port
}

func waitForReconnectExit(t *testing.T, dev *device.Device, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for dev.Reconnecting() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if dev.Reconnecting() {
		t.Fatalf("reconnect loop still running after %v", timeout)
	}
}

func testReconnectWithBackoff(ctx context.Context, dev *device.Device, ip net.IP, identity *protocol.Packet, opts *config.Config) {
	env := &transportEnv{
		tls:      &tls.Config{InsecureSkipVerify: true},
		identity: identity,
		devices:  device.NewRegistry(nil),
		plugins:  plugin.NewRegistry(log.Nop()),
		localID:  "local",
		cfg:      opts,
		logger:   log.Nop(),
	}
	env.ReconnectWithBackoff(ctx, dev, ip)
}

func parkedBluetoothDevice(t *testing.T, id, address string) *device.Device {
	t.Helper()
	path := t.TempDir() + "/devices.json"
	if err := device.SaveDevices(path, []device.DeviceInfo{{
		ID:               id,
		Name:             "Phone",
		Type:             "phone",
		State:            device.StatePaired,
		LastSeen:         time.Now(),
		BluetoothAddress: address,
	}}); err != nil {
		t.Fatal(err)
	}
	reg := device.NewRegistry(nil)
	if err := reg.Load(path, log.Nop()); err != nil {
		t.Fatal(err)
	}
	dev, ok := reg.Get(id)
	if !ok {
		t.Fatal("persisted device missing after load")
	}
	if !dev.TryReconnect() {
		t.Fatal("TryReconnect must succeed for a fresh device")
	}
	return dev
}

// A device silent past the stale horizon must exit without dialling:
// zero timers for pairs that will never return.
func TestBluetoothFallbackReady(t *testing.T) {
	cases := []struct {
		name      string
		prefer    string
		available bool
		address   string
		elapsed   time.Duration
		window    time.Duration
		want      bool
	}{
		{"lan after window", "lan", true, "AA:BB:CC:DD:EE:FF", 20 * time.Second, 20 * time.Second, true},
		{"lan before window", "lan", true, "AA:BB:CC:DD:EE:FF", 10 * time.Second, 20 * time.Second, false},
		{"lan without address", "lan", true, "", 20 * time.Second, 20 * time.Second, false},
		{"lan unavailable", "lan", false, "AA:BB:CC:DD:EE:FF", 20 * time.Second, 20 * time.Second, false},
		{"last stays on transport", "last", true, "AA:BB:CC:DD:EE:FF", 20 * time.Second, 20 * time.Second, false},
		{"bluetooth reconnects directly", "bluetooth", true, "AA:BB:CC:DD:EE:FF", 20 * time.Second, 20 * time.Second, false},
		{"zero window disables", "lan", true, "AA:BB:CC:DD:EE:FF", 20 * time.Second, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := bluetoothFallbackReady(tc.prefer, tc.available, tc.address, tc.elapsed, tc.window); got != tc.want {
				t.Fatalf("bluetoothFallbackReady = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReconnectStaleHorizonGivesUp(t *testing.T) {
	ac := newAcceptCounter(t)
	dev := parkedDevice(t, "stale-1")
	dev.SetLastSeen(time.Now().Add(-25 * time.Hour))
	dev.SetLastPort(ac.port())

	opts := parkedOpts()
	identity, err := newTestIdentity()
	if err != nil {
		t.Fatal(err)
	}
	go testReconnectWithBackoff(context.Background(), dev, net.ParseIP("127.0.0.1"), identity, opts)

	waitForReconnectExit(t, dev, 5*time.Second)
	if n := ac.count.Load(); n != 0 {
		t.Fatalf("stale device dialled %d times, want 0", n)
	}
}

// A sighting after lan_fallback_after must still dial LAN. Before the fix the
// lap took the Bluetooth branch first, and a Bluetooth failure skipped LAN for
// the rest of the stale window.
func TestReconnectSightingPastFallbackDialsLAN(t *testing.T) {
	ac := newAcceptCounter(t)
	dev := parkedBluetoothDevice(t, "wifi-return", "not-a-mac")
	dev.SetLastPort(ac.port())

	opts := parkedOpts()
	opts.Bluetooth.Prefer = "lan"
	opts.Bluetooth.LANFallbackAfter = "1ns"

	identity, err := newTestIdentity()
	if err != nil {
		t.Fatal(err)
	}
	env := &transportEnv{
		tls:      &tls.Config{InsecureSkipVerify: true},
		identity: identity,
		devices:  device.NewRegistry(nil),
		plugins:  plugin.NewRegistry(log.Nop()),
		localID:  "local",
		cfg:      opts,
		logger:   log.Nop(),
		// Report Bluetooth available so the old code would take the fallback
		// branch; DialBluetooth then fails fast on the invalid address.
		bluetoothReady: func() bool { return true },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go env.ReconnectWithBackoff(ctx, dev, net.ParseIP("127.0.0.1"))
	dev.PokeReconnect()

	deadline := time.Now().Add(5 * time.Second)
	for ac.count.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if ac.count.Load() == 0 {
		t.Fatal("sighting past the fallback window did not dial LAN")
	}
}

// A sighting poke must dial immediately even with a 1h fallback timer,
// and a burst of pokes must coalesce to a single dial (min-gap guard).
func TestReconnectWakesOnSighting(t *testing.T) {
	ac := newAcceptCounter(t)
	dev := parkedDevice(t, "roam-1")
	dev.SetLastPort(ac.port())

	opts := parkedOpts()
	identity, err := newTestIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go testReconnectWithBackoff(ctx, dev, net.ParseIP("127.0.0.1"), identity, opts)

	time.Sleep(100 * time.Millisecond) // let the loop park on the timer
	dev.PokeReconnect()
	dev.PokeReconnect()
	dev.PokeReconnect()

	deadline := time.Now().Add(5 * time.Second)
	for ac.count.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if ac.count.Load() == 0 {
		t.Fatal("sighting poke produced no dial within 5s")
	}
	time.Sleep(400 * time.Millisecond)
	if n := ac.count.Load(); n != 1 {
		t.Fatalf("sighting burst produced %d dials, want exactly 1", n)
	}
}

// Unpairing while parked must exit the loop promptly (no goroutine leak).
func TestReconnectUnpairExitsParkedLoop(t *testing.T) {
	dev := parkedDevice(t, "gone-1")

	opts := parkedOpts()
	identity, err := newTestIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go testReconnectWithBackoff(ctx, dev, net.ParseIP("192.0.2.1"), identity, opts)

	time.Sleep(100 * time.Millisecond) // let the loop park
	dev.SetState(device.StateUnpaired) // pokes the wake channel

	waitForReconnectExit(t, dev, 5*time.Second)
}

// A roam sighting while parked must redirect fallback dials: the loop is
// spawned with a dead spawn-time target, a sighting is recorded at the
// live listener address, and the poked loop must dial the sighted
// address — not keep redialling the stale spawn target.
func TestReconnectFollowsSightedAddress(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.2:0")
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			count.Add(1)
			c.Close()
		}
	}()
	t.Cleanup(func() { ln.Close() })

	dev := parkedDevice(t, "roam-2")
	dev.SetLastPort(ln.Addr().(*net.TCPAddr).Port)

	opts := parkedOpts()
	identity, err := newTestIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Spawn target is dead (refused): only the sighted address can answer.
	go testReconnectWithBackoff(ctx, dev, net.ParseIP("127.0.0.1"), identity, opts)

	time.Sleep(100 * time.Millisecond) // let the loop park on the timer
	dev.NoteSighting(net.ParseIP("127.0.0.2"))
	dev.PokeReconnect()

	deadline := time.Now().Add(5 * time.Second)
	for count.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if count.Load() == 0 {
		t.Fatal("parked loop did not dial the sighted address within 5s")
	}
}

// Legacy mode (sighting_driven=false) keeps pure-timer dials capped at
// max_backoff: the timer path must still fire without any sighting.
func TestReconnectLegacyTimerStillDials(t *testing.T) {
	ac := newAcceptCounter(t)
	dev := parkedDevice(t, "legacy-1")
	dev.SetLastPort(ac.port())
	dev.SetLastSeen(time.Now())

	opts := config.Defaults()
	opts.Reconnect.SightingDriven = false
	opts.Reconnect.InitialBackoff = "20ms"
	opts.Reconnect.MaxBackoff = "20ms"
	opts.Reconnect.FlapThreshold = "15s"

	identity, err := newTestIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go testReconnectWithBackoff(ctx, dev, net.ParseIP("127.0.0.1"), identity, opts)

	deadline := time.Now().Add(5 * time.Second)
	for ac.count.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if ac.count.Load() == 0 {
		t.Fatal("legacy timer produced no dial within 5s")
	}
}
