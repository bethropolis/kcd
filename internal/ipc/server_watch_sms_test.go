package ipc

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/testutil"
	"github.com/bethropolis/kcd/internal/transport"
)

// A bare `kcd watch` used to subscribe to every event, delivering SMS bodies
// and arming the phone. SMS has to be named.
func TestUnfilteredWatchExcludesSMS(t *testing.T) {
	bus := events.NewBus(log.Nop())
	conn, rd := startWatchStream(t, bus, nil)
	waitForSubscriber(t, bus, events.TypeBatteryUpdate)

	bus.Publish(events.TypeSMSIncoming, "dev1", map[string]any{"body": "Yes", "sender": "707"})
	bus.Publish(events.TypeBatteryUpdate, "dev1", map[string]any{"charge": 42})

	got := drainEvents(conn, rd, 400*time.Millisecond)
	if _, ok := got[events.TypeSMSIncoming]; ok {
		t.Error("bare watch received sms.incoming")
	}
	if _, ok := got[events.TypeBatteryUpdate]; !ok {
		t.Errorf("bare watch dropped battery.update; got %v", eventKeys(got))
	}
}

func TestWatchClientDisconnectReleasesSubscriberAtIdle(t *testing.T) {
	bus := events.NewBus(log.Nop())
	conn, _ := startWatchStream(t, bus, nil)
	waitForSubscriber(t, bus, events.TypeBatteryUpdate)

	_ = conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !bus.HasSubscribers(events.TypeBatteryUpdate) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("subscriber still registered after client disconnect at idle")
}

func TestWatchDeliversSMSWhenNamed(t *testing.T) {
	bus := events.NewBus(log.Nop())
	conn, rd := startWatchStream(t, bus, []string{"sms.incoming"})
	waitForSubscriber(t, bus, events.TypeSMSIncoming)

	bus.Publish(events.TypeSMSIncoming, "dev1", map[string]any{"body": "Yes", "sender": "707"})

	got := drainEvents(conn, rd, time.Second)
	if _, ok := got[events.TypeSMSIncoming]; !ok {
		t.Errorf("-e sms.incoming received nothing; got %v", eventKeys(got))
	}
}

func TestNamedFilterStillDeliversItsOwnTypes(t *testing.T) {
	bus := events.NewBus(log.Nop())
	conn, rd := startWatchStream(t, bus, []string{"battery.update"})
	waitForSubscriber(t, bus, events.TypeBatteryUpdate)

	bus.Publish(events.TypeBatteryUpdate, "dev1", map[string]any{"charge": 42})
	bus.Publish(events.TypeNotification, "dev1", map[string]any{"title": "hi"})

	got := drainEvents(conn, rd, 400*time.Millisecond)
	if _, ok := got[events.TypeBatteryUpdate]; !ok {
		t.Errorf("dropped the requested type; got %v", eventKeys(got))
	}
	if _, ok := got[events.TypeNotification]; ok {
		t.Error("received a type that was not requested")
	}
}

func TestWatchHandlesNotificationsKeepsDefaultEvents(t *testing.T) {
	bus := events.NewBus(log.Nop())
	logger := log.NewTest(t)
	sock := filepath.Join(testutil.ShortTempDir(t), "watch-handles-default.sock")
	srv := NewServer(sock, NewHandler(device.NewRegistry(nil), plugin.NewRegistry(logger), bus), logger)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Listen(ctx) }()
	t.Cleanup(cancel)

	conn := dialWatchPayload(t, sock, WatchPayload{Handles: []string{"notifications"}})
	t.Cleanup(func() { conn.Close() })
	rd := bufio.NewReader(conn)
	_, _ = rd.ReadBytes('\n')
	_, _ = rd.ReadBytes('\n')
	waitForSubscriber(t, bus, events.TypeBatteryUpdate)

	bus.Publish(events.TypeBatteryUpdate, "dev1", map[string]any{"charge": 42})
	bus.Publish(events.TypeNotification, "dev1", map[string]any{"title": "hello"})
	got := drainEvents(conn, rd, time.Second)
	if _, ok := got[events.TypeBatteryUpdate]; !ok {
		t.Fatalf("handles-only watch dropped default event: %v", eventKeys(got))
	}
	if _, ok := got[events.TypeNotification]; !ok {
		t.Fatalf("handles-only watch dropped notification: %v", eventKeys(got))
	}
}

func TestWatchHandlesNotificationsAddsFilterAndReleasesOwnership(t *testing.T) {
	bus := events.NewBus(log.Nop())
	logger := log.NewTest(t)
	owner := &notificationOwnerStub{acquired: make(chan struct{}, 1), released: make(chan struct{}, 1)}
	plugs := plugin.NewRegistry(logger)
	plugs.Register(owner)
	sock := filepath.Join(testutil.ShortTempDir(t), "watch-handles.sock")
	srv := NewServer(sock, NewHandler(device.NewRegistry(nil), plugs, bus), logger)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Listen(ctx) }()
	t.Cleanup(cancel)
	conn := dialWatchPayload(t, sock, WatchPayload{Events: []string{"battery.update"}, Handles: []string{"notifications"}})
	t.Cleanup(func() { conn.Close() })
	rd := bufio.NewReader(conn)
	_, _ = rd.ReadBytes('\n')
	_, _ = rd.ReadBytes('\n')
	waitForSubscriber(t, bus, events.TypeNotification)
	select {
	case <-owner.acquired:
	case <-time.After(time.Second):
		t.Fatal("watch did not acquire notification ownership")
	}
	if owner.active.Load() != 1 {
		t.Fatalf("active notification owners = %d, want 1", owner.active.Load())
	}
	bus.Publish(events.TypeNotification, "dev1", map[string]any{"title": "hello"})
	got := drainEvents(conn, rd, time.Second)
	if _, ok := got[events.TypeNotification]; !ok {
		t.Fatalf("handles claim did not deliver notification: %v", eventKeys(got))
	}
	_ = conn.Close()
	bus.Publish(events.TypeNotification, "dev1", map[string]any{"title": "disconnect probe"})
	select {
	case <-owner.released:
	case <-time.After(time.Second):
		t.Fatal("notification ownership was not released after disconnect")
	}
	if owner.active.Load() != 0 {
		t.Fatalf("active notification owners after disconnect = %d, want 0", owner.active.Load())
	}
}

func TestReadOnlyWatchRejectsNotificationHandles(t *testing.T) {
	bus := events.NewBus(log.Nop())
	logger := log.NewTest(t)
	owner := &notificationOwnerStub{acquired: make(chan struct{}, 1), released: make(chan struct{}, 1)}
	plugs := plugin.NewRegistry(logger)
	plugs.Register(owner)
	sock := filepath.Join(testutil.ShortTempDir(t), "watch-handles-readonly.sock")
	srv := NewReadOnlyServer(sock, NewHandler(device.NewRegistry(nil), plugs, bus), logger)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Listen(ctx) }()
	t.Cleanup(cancel)

	conn := dialWatchPayload(t, sock, WatchPayload{Handles: []string{"notifications"}})
	defer conn.Close()
	rd := bufio.NewReader(conn)
	line, err := rd.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.OK || resp.Code != CodePermissionDenied {
		t.Fatalf("read-only handles watch = %+v, want permission_denied", resp)
	}
	select {
	case <-owner.acquired:
		t.Fatal("read-only watch acquired notification ownership")
	default:
	}
}

type pairingKeyStub struct{ key string }

func (pairingKeyStub) Name() string            { return "pairing-key-test" }
func (pairingKeyStub) IncomingTypes() []string { return nil }
func (pairingKeyStub) OutgoingTypes() []string { return nil }
func (pairingKeyStub) Timeout() time.Duration  { return 0 }
func (pairingKeyStub) Handle(context.Context, device.Peer, *protocol.Packet) error {
	return nil
}
func (pairingKeyStub) OnConnect(device.Peer)    {}
func (pairingKeyStub) OnDisconnect(device.Peer) {}
func (s pairingKeyStub) PairingVerificationKey(string) string {
	return s.key
}

func TestReadOnlyWatchStripsVerificationKeyFromSnapshot(t *testing.T) {
	bus := events.NewBus(log.Nop())
	logger := log.NewTest(t)
	devices := device.NewRegistry(nil)
	dev := device.NewDevice("pending", "Pending Phone", "phone", logger)
	dev.SetState(device.StatePairRequestedByPeer)
	devices.Add(dev)
	plugs := plugin.NewRegistry(logger)
	plugs.Register(pairingKeyStub{key: "123456"})
	sock := filepath.Join(testutil.ShortTempDir(t), "watch-readonly-snap.sock")
	srv := NewReadOnlyServer(sock, NewHandler(devices, plugs, bus), logger)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Listen(ctx) }()
	t.Cleanup(cancel)

	conn := dialWatchPayload(t, sock, WatchPayload{})
	defer conn.Close()
	rd := bufio.NewReader(conn)
	if _, err := rd.ReadBytes('\n'); err != nil { // ack
		t.Fatal(err)
	}
	line, err := rd.ReadBytes('\n') // state.snapshot
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(line), "123456") {
		t.Fatalf("read-only snapshot leaked verificationKey: %s", line)
	}
	var snap struct {
		Payload struct {
			Devices []struct {
				VerificationKey string `json:"verificationKey"`
			} `json:"devices"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(line, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Payload.Devices) != 1 || snap.Payload.Devices[0].VerificationKey != "" {
		t.Fatalf("read-only snapshot devices = %+v, want verificationKey stripped", snap.Payload.Devices)
	}

	// Content events stay out of the read-only stream even unfiltered.
	bus.Publish(events.TypeNotification, "pending", map[string]any{"title": "secret"})
	got := drainEvents(conn, rd, 400*time.Millisecond)
	if _, ok := got[events.TypeNotification]; ok {
		t.Error("read-only watch received notification content")
	}
}

type replayStub struct{}

func (replayStub) Name() string            { return "replay-test" }
func (replayStub) IncomingTypes() []string { return nil }
func (replayStub) OutgoingTypes() []string { return nil }
func (replayStub) Timeout() time.Duration  { return 0 }
func (replayStub) Handle(context.Context, device.Peer, *protocol.Packet) error {
	return nil
}
func (replayStub) OnConnect(device.Peer)    {}
func (replayStub) OnDisconnect(device.Peer) {}
func (replayStub) Replay(deviceID string) []events.Event {
	return []events.Event{
		{Type: events.TypeConnectivityUpdate, DeviceID: deviceID, Payload: map[string]any{"network": "wifi"}},
		{Type: events.TypeMprisUpdate, DeviceID: deviceID, Payload: map[string]any{"title": "replayed"}},
	}
}

func TestWatchInitialDumpRespectsFilters(t *testing.T) {
	bus := events.NewBus(log.Nop())
	bus.Publish(events.TypeBatteryUpdate, "dev1", map[string]any{"charge": 55})

	logger := log.NewTest(t)
	devices := device.NewRegistry(nil)
	dev := device.NewDevice("dev1", "Phone", "phone", logger)
	dev.SetState(device.StatePaired)
	devices.Add(dev)
	dev.UpdateBattery(55, false)

	local, remote := net.Pipe()
	defer remote.Close()
	devCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dev.Connect(devCtx, transport.NewConn(tls.Client(local, &tls.Config{InsecureSkipVerify: true})), nil, nil, nil)
	defer dev.Disconnect()

	plugs := plugin.NewRegistry(logger)
	plugs.Register(replayStub{})
	sock := filepath.Join(testutil.ShortTempDir(t), "watch-initdump.sock")
	srv := NewServer(sock, NewHandler(devices, plugs, bus), logger)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Listen(ctx) }()
	t.Cleanup(cancel)

	dial := func(payload WatchPayload) (net.Conn, *bufio.Reader) {
		conn := dialWatchPayload(t, sock, payload)
		rd := bufio.NewReader(conn)
		if _, err := rd.ReadBytes('\n'); err != nil { // ok line
			t.Fatal(err)
		}
		snapLine, err := rd.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var snap struct {
			Type events.EventType `json:"type"`
			Seq  *uint64          `json:"seq"`
		}
		if err := json.Unmarshal(snapLine, &snap); err != nil {
			t.Fatal(err)
		}
		if snap.Type != events.TypeStateSnapshot {
			t.Fatalf("second line type = %q, want state.snapshot", snap.Type)
		}
		if snap.Seq == nil {
			t.Fatal("state.snapshot carries no seq")
		}
		return conn, rd
	}

	filtered := dialWatchPayload(t, sock, WatchPayload{Events: []string{"battery.update"}})
	defer filtered.Close()
	frd := bufio.NewReader(filtered)
	if _, err := frd.ReadBytes('\n'); err != nil {
		t.Fatal(err)
	}
	snapLine, err := frd.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Seq *uint64 `json:"seq"`
	}
	if err := json.Unmarshal(snapLine, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Seq == nil {
		t.Fatal("state.snapshot carries no seq")
	}
	got := drainEvents(filtered, frd, 400*time.Millisecond)
	if _, ok := got[events.TypeBatteryUpdate]; !ok {
		t.Errorf("filtered watch missed initial battery.update; got %v", eventKeys(got))
	}
	for _, typ := range []events.EventType{events.TypeDeviceConnected, events.TypeConnectivityUpdate, events.TypeMprisUpdate} {
		if _, ok := got[typ]; ok {
			t.Errorf("filtered watch received unrequested initial %q", typ)
		}
	}

	// An unfiltered watch still receives the connected announcement and the
	// replayed plugin events.
	unfiltered, urd := dial(WatchPayload{})
	defer unfiltered.Close()
	got = drainEvents(unfiltered, urd, 400*time.Millisecond)
	for _, typ := range []events.EventType{events.TypeDeviceConnected, events.TypeBatteryUpdate, events.TypeConnectivityUpdate, events.TypeMprisUpdate} {
		if _, ok := got[typ]; !ok {
			t.Errorf("unfiltered watch missed initial %q; got %v", typ, eventKeys(got))
		}
	}
}

type notificationOwnerStub struct {
	active   atomic.Int64
	acquired chan struct{}
	released chan struct{}
}

func (*notificationOwnerStub) Name() string            { return "notification-owner-test" }
func (*notificationOwnerStub) IncomingTypes() []string { return nil }
func (*notificationOwnerStub) OutgoingTypes() []string { return nil }
func (*notificationOwnerStub) Timeout() time.Duration  { return 0 }
func (*notificationOwnerStub) Handle(context.Context, device.Peer, *protocol.Packet) error {
	return nil
}
func (*notificationOwnerStub) OnConnect(device.Peer)    {}
func (*notificationOwnerStub) OnDisconnect(device.Peer) {}
func (p *notificationOwnerStub) AcquireNotificationHandler() func() {
	p.active.Add(1)
	p.acquired <- struct{}{}
	return func() {
		p.active.Add(-1)
		p.released <- struct{}{}
	}
}

func startWatchStream(t *testing.T, bus *events.Bus, filters []string) (net.Conn, *bufio.Reader) {
	t.Helper()

	sock := filepath.Join(testutil.ShortTempDir(t), "watch.sock")
	logger := log.NewTest(t)
	h := NewHandler(device.NewRegistry(nil), plugin.NewRegistry(logger), bus)
	srv := NewServer(sock, h, logger)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Listen(ctx) }()
	t.Cleanup(cancel)

	conn := dialWatch(t, sock, filters)
	t.Cleanup(func() { conn.Close() })

	rd := bufio.NewReader(conn)
	_, _ = rd.ReadBytes('\n')
	_, _ = rd.ReadBytes('\n')

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	return conn, rd
}

func dialWatch(t *testing.T, sock string, filters []string) net.Conn {
	t.Helper()
	return dialWatchPayload(t, sock, WatchPayload{Events: filters})
}

func dialWatchPayload(t *testing.T, sock string, payload WatchPayload) net.Conn {
	t.Helper()
	waitForSocket(t, sock)

	conn, err := (&net.Dialer{}).DialContext(context.Background(), "unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	req := Request{Command: CmdWatch}
	if len(payload.Events) > 0 || len(payload.Handles) > 0 {
		data, _ := json.Marshal(payload)
		req.Payload = data
	}
	line, _ := json.Marshal(req)
	if _, err := conn.Write(append(line, '\n')); err != nil {
		t.Fatalf("write request: %v", err)
	}
	return conn
}

// drainEvents collects events until the stream is quiet for settle. Each read
// gets its own short deadline so a missing event ends the test instead of
// hanging it.
func drainEvents(conn net.Conn, rd *bufio.Reader, settle time.Duration) map[events.EventType]events.Event {
	got := make(map[events.EventType]events.Event)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(settle))
		line, err := rd.ReadBytes('\n')
		if err != nil {
			return got
		}
		var ev events.Event
		if json.Unmarshal(line, &ev) == nil {
			got[ev.Type] = ev
		}
	}
}

func eventKeys(m map[events.EventType]events.Event) []events.EventType {
	out := make([]events.EventType, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// The watch subscribes before writing the snapshot, but the initial writes are
// still asynchronous from the test's perspective. Wait for the subscriber
// before publishing in tests that expect a live event.
func waitForSubscriber(t *testing.T, bus *events.Bus, typ events.EventType) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if bus.HasSubscribers(typ) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no subscriber for %q within the deadline", typ)
}

func waitForSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := (&net.Dialer{}).DialContext(context.Background(), "unix", path); err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("socket %s never appeared", path)
}

func TestReadOnlyDevicesStripsVerificationKey(t *testing.T) {
	logger := log.NewTest(t)
	devices := device.NewRegistry(nil)
	dev := device.NewDevice("pending", "Pending Phone", "phone", logger)
	dev.SetState(device.StatePairRequestedByPeer)
	devices.Add(dev)
	plugs := plugin.NewRegistry(logger)
	plugs.Register(pairingKeyStub{key: "123456"})

	handler := NewHandler(devices, plugs, nil)
	handler.Register(CmdDevices, func(Request) Response {
		infos := []DeviceSummary{SummarizeDevice(dev, plugs)}
		data, _ := json.Marshal(infos)
		return Response{OK: true, Data: data}
	})

	roundTrip := func(makeServer func(string, *Handler, log.Logger) *Server) string {
		t.Helper()
		sock := filepath.Join(testutil.ShortTempDir(t), "devices.sock")
		srv := makeServer(sock, handler, logger)
		ctx, cancel := context.WithCancel(context.Background())
		go func() { _ = srv.Listen(ctx) }()
		t.Cleanup(cancel)

		waitForSocket(t, sock)
		conn, err := (&net.Dialer{}).DialContext(context.Background(), "unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := conn.Write([]byte("{\"cmd\":\"devices\"}\n")); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(conn).ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		return string(line)
	}

	if got := roundTrip(NewServer); !strings.Contains(got, `"verificationKey":"123456"`) {
		t.Fatalf("primary socket devices response missing verificationKey: %s", got)
	}
	if got := roundTrip(NewReadOnlyServer); strings.Contains(got, "123456") {
		t.Fatalf("read-only devices response leaked verificationKey: %s", got)
	}
}
