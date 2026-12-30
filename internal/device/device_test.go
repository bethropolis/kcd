package device

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

func TestRegistryGetOrCreateSingleInstance(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(8, events.TypeDeviceAdded)
	defer sub.Close()
	reg := NewRegistry(bus)
	logger := log.NewTest(t)

	const workers = 16
	results := make([]*Device, workers)
	created := make([]bool, workers)
	done := make(chan struct{})
	for i := range workers {
		go func(i int) {
			defer func() { done <- struct{}{} }()
			results[i], created[i] = reg.GetOrCreate("dev1", func() *Device {
				return NewDevice("dev1", "Phone", "phone", logger)
			})
		}(i)
	}
	for range workers {
		<-done
	}
	createdCount := 0
	for i := range workers {
		if results[i] != results[0] {
			t.Fatalf("worker %d got a different Device instance", i)
		}
		if created[i] {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("created count = %d, want exactly 1", createdCount)
	}
	select {
	case <-sub.C:
	default:
		t.Fatal("device.added not published for created device")
	}
	select {
	case <-sub.C:
		t.Fatal("duplicate device.added published")
	default:
	}
}

func TestRegistry_Deduplicate(t *testing.T) {
	reg := NewRegistry(nil)
	logger := log.NewTest(t)

	d1 := NewDevice("123", "Phone 1", "phone", logger)
	d2 := NewDevice("123", "Phone 2", "phone", logger)

	reg.Add(d1)
	reg.Add(d2)

	devices := reg.List()
	if len(devices) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devices))
	}

	if devices[0].Name() != "Phone 2" {
		t.Errorf("expected updated name 'Phone 2', got %q", devices[0].Name())
	}
}

// device.added must publish the full device view: a name-only payload leaves
// a client with nothing but the event envelope and forces it to invent a
// state and connected flag.
func TestRegistry_AddPublishesDeviceInfo(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(0, events.TypeDeviceAdded)
	defer sub.Close()

	reg := NewRegistry(bus)
	reg.Add(NewDevice("dev1", "Pixel 8", "phone", log.Nop()))

	select {
	case ev := <-sub.C:
		info, ok := ev.Payload.(DeviceInfo)
		if !ok {
			t.Fatalf("payload is %T, want DeviceInfo", ev.Payload)
		}
		if info.ID != "dev1" || info.Name != "Pixel 8" || info.Type != "phone" {
			t.Errorf("payload lost identity fields: %+v", info)
		}
		if info.State != StateUnpaired {
			t.Errorf("State = %v, want %v so a client need not guess", info.State, StateUnpaired)
		}
		if info.Connected {
			t.Error("Connected = true for a device that has never connected")
		}
	case <-time.After(time.Second):
		t.Fatal("no device.added event published")
	}
}

func TestReconnectBackoff(t *testing.T) {
	max := 60 * time.Second
	tests := []struct {
		attempt  int
		expected time.Duration
	}{
		{0, 2 * time.Second},
		{1, 4 * time.Second},
		{2, 8 * time.Second},
		{3, 16 * time.Second},
		{5, 60 * time.Second}, // Caps out
		{10, 60 * time.Second},
	}

	for _, tt := range tests {
		actual := ReconnectBackoff(tt.attempt, max)
		if actual != tt.expected {
			t.Errorf("attempt %d: expected %v, got %v", tt.attempt, tt.expected, actual)
		}
	}
}

func TestDevice_ReconnectAttempt(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("123", "Phone", "phone", logger)

	if got := d.ReconnectAttempt(); got != 0 {
		t.Fatalf("expected initial attempt 0, got %d", got)
	}

	d.SetReconnectAttempt(3)
	if got := d.ReconnectAttempt(); got != 3 {
		t.Fatalf("expected attempt 3, got %d", got)
	}

	d.ResetReconnectAttempt()
	if got := d.ReconnectAttempt(); got != 0 {
		t.Fatalf("expected attempt 0 after reset, got %d", got)
	}
}

func TestDevice_ConnectionAge(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("123", "Phone", "phone", logger)

	if got := d.ConnectionAge(); got != 0 {
		t.Fatalf("expected 0 for never-connected device, got %v", got)
	}

	left, right := net.Pipe()
	conn := transport.NewConn(tls.Client(left, &tls.Config{InsecureSkipVerify: true}))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.Connect(ctx, conn, nil, nil, nil)

	if got := d.ConnectionAge(); got <= 0 {
		t.Fatalf("expected positive age after connect, got %v", got)
	}

	time.Sleep(20 * time.Millisecond)
	if got := d.ConnectionAge(); got < 20*time.Millisecond {
		t.Errorf("expected age to grow past 20ms, got %v", got)
	}

	// Tear down: closing the pipe unblocks readLoop, which clears the
	// connection. Wait for it so no goroutine logs after the test returns.
	_ = right.Close()
	deadline := time.Now().Add(2 * time.Second)
	for d.IsConnected() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	d.Disconnect()
}

func TestTCPConnectRetainsBluetoothAddress(t *testing.T) {
	d := NewDevice("123", "Phone", "phone", log.NewTest(t))
	btLocal, btPeer := net.Pipe()
	defer btPeer.Close()
	btConn := transport.NewBluetoothConn(btLocal, "AA:BB:CC:DD:EE:FF", nil)
	d.Connect(context.Background(), btConn, nil, nil, nil)
	if got := d.BluetoothAddress(); got != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("bluetooth address after BT connect = %q", got)
	}

	tcpConn, tcpPeer := pipeConn(t)
	defer tcpPeer.Close()
	d.Connect(context.Background(), tcpConn, nil, nil, nil)
	if got := d.BluetoothAddress(); got != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("TCP connect erased bluetooth address: %q", got)
	}
	if got := d.TransportKind(); got != transport.KindTCP {
		t.Fatalf("active transport = %q, want tcp", got)
	}

	d.Disconnect()
	waitConnected(t, d, false)
}

func TestDevice_BatterySeen(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("bat-seen", "Phone", "phone", logger)

	if d.HasBattery() {
		t.Error("fresh device must report no battery reading")
	}
	if got := d.BatteryAge(); got >= 0 {
		t.Errorf("fresh device battery age must be negative, got %v", got)
	}

	d.UpdateBattery(80, true)
	if !d.HasBattery() {
		t.Error("device must report a reading after UpdateBattery")
	}
	if charge, charging := d.GetBattery(); charge != 80 || !charging {
		t.Errorf("GetBattery = (%d, %v), want (80, true)", charge, charging)
	}
	if got := d.BatteryAge(); got < 0 {
		t.Errorf("battery age must be non-negative after a reading, got %v", got)
	}

	// A true zero is a real reading, not an unknown.
	d2 := NewDevice("bat-zero", "Phone", "phone", logger)
	d2.UpdateBattery(0, false)
	if !d2.HasBattery() {
		t.Error("true 0% reading must count as seen")
	}
}

func TestDeviceInfoDialTargetRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/devices.json"

	infos := []DeviceInfo{
		{ID: "paired-1", Name: "Phone", Type: "phone", State: StatePaired, LastIP: "192.168.1.20", LastPort: 1716},
		{ID: "fresh-1", Name: "New", Type: "phone", State: StateUnpaired},
	}
	if err := SaveDevices(path, infos); err != nil {
		t.Fatalf("SaveDevices failed: %v", err)
	}
	loaded, err := LoadDevices(path)
	if err != nil {
		t.Fatalf("LoadDevices failed: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("expected 2 devices, got %d", len(loaded))
	}

	ip, port := loaded[0].DialTarget()
	if ip == nil || ip.String() != "192.168.1.20" || port != 1716 {
		t.Errorf("dial target not preserved: ip=%v port=%d", ip, port)
	}
	if ip, port := loaded[1].DialTarget(); ip != nil || port != 0 {
		t.Errorf("device without target must yield nil/0, got %v/%d", ip, port)
	}
}

func TestDeviceInfoDialTargetRejectsGarbage(t *testing.T) {
	cases := []struct {
		name     string
		info     DeviceInfo
		wantIP   bool
		wantPort int
	}{
		{"valid", DeviceInfo{LastIP: "10.0.0.5", LastPort: 1716}, true, 1716},
		{"garbage ip", DeviceInfo{LastIP: "not-an-ip", LastPort: 1716}, false, 0},
		{"empty ip", DeviceInfo{LastPort: 1716}, false, 0},
		{"hostname not ip", DeviceInfo{LastIP: "phone.local", LastPort: 1716}, false, 0},
		{"zero port falls back", DeviceInfo{LastIP: "10.0.0.5"}, true, 0},
		{"port out of range", DeviceInfo{LastIP: "10.0.0.5", LastPort: 99999}, true, 0},
		{"negative port", DeviceInfo{LastIP: "10.0.0.5", LastPort: -1}, true, 0},
		{"ipv6", DeviceInfo{LastIP: "fd00::5", LastPort: 1716}, true, 1716},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ip, port := tc.info.DialTarget()
			if (ip != nil) != tc.wantIP || port != tc.wantPort {
				t.Errorf("DialTarget() = (%v, %d), want ip-present=%v port=%d",
					ip, port, tc.wantIP, tc.wantPort)
			}
		})
	}
}

// pipeConn builds a transport.Conn over an in-memory pipe without a TLS
// handshake. Closing peer tears the session down through the readLoop,
// exactly like a dropped TCP connection.
func pipeConn(t *testing.T) (*transport.Conn, net.Conn) {
	t.Helper()
	left, right := net.Pipe()
	return transport.NewConn(tls.Client(left, &tls.Config{InsecureSkipVerify: true})), right
}

func waitConnected(t *testing.T, d *Device, want bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for d.IsConnected() != want && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if d.IsConnected() != want {
		t.Fatalf("expected connected=%v", want)
	}
}

// waitCounter polls an atomic counter to a value. Callbacks fire on device
// goroutines, so tests must never read plain ints set from them.
func waitCounter(t *testing.T, c *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for c.Load() != want && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if c.Load() != want {
		t.Fatalf("expected counter %d, got %d", want, c.Load())
	}
}

// quiesce drains every session loop so no goroutine logs after the test
// returns (zaptest panics on late logs).
func quiesce(t *testing.T, d *Device) {
	t.Helper()
	d.mu.RLock()
	quiet := d.conn == nil
	d.mu.RUnlock()
	deadline := time.Now().Add(2 * time.Second)
	for !quiet && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		d.mu.RLock()
		quiet = d.conn == nil
		d.mu.RUnlock()
	}
	time.Sleep(100 * time.Millisecond)
}

// readAny asserts the writer loop delivers bytes to peer within the deadline.
func readAny(t *testing.T, peer net.Conn) {
	t.Helper()
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	n, err := peer.Read(buf)
	_ = peer.SetReadDeadline(time.Time{})
	if err != nil {
		t.Fatalf("expected bytes from writer loop, got error: %v", err)
	}
	if n == 0 {
		t.Fatal("expected bytes from writer loop, got 0")
	}
}

func TestDevice_ReplaceOnNewAuth(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("dup", "Phone", "phone", logger)
	var connects, disconnects atomic.Int32

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a, rightA := pipeConn(t)
	d.Connect(ctx, a, nil,
		func(*Device) { connects.Add(1) },
		func(*Device, uint64) { disconnects.Add(1) })
	b, rightB := pipeConn(t)
	d.Connect(ctx, b, nil,
		func(*Device) { connects.Add(1) },
		func(*Device, uint64) { disconnects.Add(1) })

	if !d.IsConnected() {
		t.Fatal("device must stay connected after replace")
	}

	_ = rightA.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := rightA.Read(make([]byte, 1)); err == nil {
		t.Fatal("old connection must be closed on replace")
	}
	_ = rightA.Close()

	time.Sleep(50 * time.Millisecond)
	if disconnects.Load() != 0 {
		t.Fatalf("superseded disconnect must not fire onDisconnect, got %d", disconnects.Load())
	}

	d.SetState(StatePaired)
	pkt, err := protocol.NewPacket("kdeconnect.ping", map[string]any{})
	if err != nil {
		t.Fatalf("build ping packet: %v", err)
	}
	if err := d.Send(pkt); err != nil {
		t.Fatalf("Send after replace: %v", err)
	}
	readAny(t, rightB)

	_ = rightB.Close()
	d.Disconnect()
	waitCounter(t, &disconnects, 1)
	quiesce(t, d)
}

func TestDevice_SupersededDisconnectSilent(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("sup", "Phone", "phone", logger)
	var disconnects atomic.Int32

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a, rightA := pipeConn(t)
	d.Connect(ctx, a, nil, nil, func(*Device, uint64) { disconnects.Add(1) })
	b, rightB := pipeConn(t)
	d.Connect(ctx, b, nil, nil, func(*Device, uint64) { disconnects.Add(1) })

	_ = rightA.Close()
	time.Sleep(80 * time.Millisecond)
	if disconnects.Load() != 0 {
		t.Fatalf("superseded session death must not fire onDisconnect, got %d", disconnects.Load())
	}
	if !d.IsConnected() {
		t.Fatal("replacement session must remain connected")
	}

	_ = rightB.Close()
	waitCounter(t, &disconnects, 1)
	waitConnected(t, d, false)
	quiesce(t, d)
}

func TestDevice_ReplaceClosesOld(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("rep", "Phone", "phone", logger)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a, rightA := pipeConn(t)
	d.Connect(ctx, a, nil, nil, nil)
	b, rightB := pipeConn(t)
	defer rightB.Close()
	d.Connect(ctx, b, nil, nil, nil)
	c, rightC := pipeConn(t)
	defer rightC.Close()
	d.Connect(ctx, c, nil, nil, nil)

	_ = rightA.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := rightA.Read(make([]byte, 1)); err == nil {
		t.Fatal("oldest connection must be closed on replace")
	}
	_ = rightA.Close()

	d.SetState(StatePaired)
	pkt, err := protocol.NewPacket("kdeconnect.ping", map[string]any{})
	if err != nil {
		t.Fatalf("build ping packet: %v", err)
	}
	if err := d.Send(pkt); err != nil {
		t.Fatalf("Send after replace: %v", err)
	}
	readAny(t, rightC)

	d.Disconnect()
	waitConnected(t, d, false)
	quiesce(t, d)
}

func TestDevice_CooldownWindow(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("cd", "Phone", "phone", logger)

	if d.InCooldown() {
		t.Fatal("fresh device must not be in cooldown")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, rightA := pipeConn(t)
	defer rightA.Close()
	d.Connect(ctx, a, nil, nil, nil)

	if !d.InCooldown() {
		t.Fatal("device must be in cooldown right after connect")
	}

	d.mu.Lock()
	d.lastConnect = time.Now().Add(-(reconnectCooldown + time.Second))
	d.mu.Unlock()
	if d.InCooldown() {
		t.Fatal("cooldown must lapse after the window")
	}
	d.Disconnect()
	quiesce(t, d)
}

func TestDevice_NoteSightingRoamConfirm(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("roam", "Phone", "phone", logger)
	d.SetLastIP(net.ParseIP("192.168.1.10"))

	other := net.ParseIP("192.168.1.20")
	if d.NoteSighting(other) {
		t.Fatal("single sighting must not confirm a roam")
	}
	if !d.NoteSighting(other) {
		t.Fatal("repeated sighting at a new address must confirm a roam")
	}
	if d.NoteSighting(net.ParseIP("192.168.1.10")) {
		t.Fatal("sighting at the known address must not confirm a roam")
	}
	if d.NoteSighting(other) {
		t.Fatal("wobble must not confirm a roam")
	}
}

// The dispatch gate is opened from Connect's onConnect callback. It must see
// the session already installed, or an older session's asynchronous
// OnDisconnect can close the gate after the new connection starts.
func TestConnectRunsOnConnectAfterSessionInstalled(t *testing.T) {
	dev := NewDevice("connect-order", "Phone", "phone", log.Nop())
	left, right := net.Pipe()
	defer right.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := make(chan struct{})
	dev.Connect(ctx, transport.NewBluetoothConn(left, "AA:BB:CC:DD:EE:FF", nil), nil, func(d *Device) {
		if !d.IsConnected() {
			t.Error("onConnect ran before the session was installed")
		}
		close(called)
	}, nil)

	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("onConnect did not run")
	}
	dev.Disconnect()
}

func TestDeviceConnectedEventIncludesConnectedSince(t *testing.T) {
	bus := events.NewBus(log.Nop())
	sub := bus.Subscribe(0, events.TypeDeviceConnected)
	defer sub.Close()
	conn, peer := pipeConn(t)
	defer peer.Close()

	d := NewDevice("phone", "Phone", "phone", log.Nop())
	d.SetBus(bus)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.Connect(ctx, conn, nil, nil, nil)
	defer d.Disconnect()

	select {
	case event := <-sub.C:
		payload, ok := event.Payload.(map[string]interface{})
		if !ok {
			t.Fatalf("connected payload is %T, want map", event.Payload)
		}
		connectedSince, ok := payload["connectedSince"].(int64)
		if !ok || connectedSince == 0 {
			t.Fatalf("connectedSince = %#v, want a nonzero Unix nanosecond timestamp", payload["connectedSince"])
		}
	case <-time.After(time.Second):
		t.Fatal("device.connected event was not published")
	}
}

func TestDevice_ConcurrentConnectNoDuplicateLifecycle(t *testing.T) {
	logger := log.NewTest(t)
	d := NewDevice("race", "Phone", "phone", logger)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const n = 16
	counts := make([]*atomic.Int32, n)
	peers := make([]net.Conn, n)
	for i := range counts {
		counts[i] = &atomic.Int32{}
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			conn, peer := pipeConn(t)
			peers[i] = peer
			<-start
			d.Connect(ctx, conn, nil,
				func(*Device) { counts[i].Add(1) },
				func(*Device, uint64) {})
		}(i)
	}
	close(start)
	wg.Wait()

	total := int32(0)
	for i, c := range counts {
		if got := c.Load(); got > 1 {
			t.Fatalf("connect %d ran OnConnect %d times, want at most 1", i, got)
		}
		total += c.Load()
	}
	if total == 0 {
		t.Fatal("no Connect ran its lifecycle; the surviving session must")
	}
	if !d.IsConnected() {
		t.Fatal("device must be connected after concurrent connects")
	}
	// Only the surviving session's peer may still be open: a superseded
	// Connect that returned early without closing the connection it
	// replaced would leave its peer open here.
	openPeers := 0
	for _, peer := range peers {
		_ = peer.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		var b [1]byte
		_, err := peer.Read(b[:])
		if err == nil {
			openPeers++
			continue
		}
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			openPeers++
		}
	}
	if openPeers != 1 {
		t.Fatalf("%d peers still open after concurrent connects, want 1 (leaked connections)", openPeers)
	}
	for _, peer := range peers {
		_ = peer.Close()
	}
	d.Disconnect()
	quiesce(t, d)
}
