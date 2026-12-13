package ipc

import (
	"bufio"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/testutil"
)

// The request-line read deadline must not kill a watch stream: the client
// sends nothing after subscribing, so the deadline firing is not peer-gone.
func TestWatchStaysOpenPastReadDeadline(t *testing.T) {
	const shortDeadline = 75 * time.Millisecond

	bus := events.NewBus(log.Nop())
	logger := log.NewTest(t)
	sock := filepath.Join(testutil.ShortTempDir(t), "watch-deadline.sock")
	srv := NewServer(sock, NewHandler(device.NewRegistry(nil), plugin.NewRegistry(logger), bus), logger)
	srv.readDeadline = shortDeadline
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = srv.Listen(ctx) }()
	t.Cleanup(cancel)

	conn := dialWatchPayload(t, sock, WatchPayload{Events: []string{"battery.update"}})
	t.Cleanup(func() { conn.Close() })
	rd := bufio.NewReader(conn)
	_, _ = rd.ReadBytes('\n')
	_, _ = rd.ReadBytes('\n')
	waitForSubscriber(t, bus, events.TypeBatteryUpdate)

	// Well past the deadline armed when this connection was accepted.
	<-time.After(3 * shortDeadline)
	if !bus.HasSubscribers(events.TypeBatteryUpdate) {
		t.Fatal("watch subscriber dropped after the request-line read deadline")
	}

	bus.Publish(events.TypeBatteryUpdate, "dev1", map[string]any{"charge": 42})
	got := drainEvents(conn, rd, time.Second)
	if _, ok := got[events.TypeBatteryUpdate]; !ok {
		t.Errorf("watch past read deadline missed live event; got %v", eventKeys(got))
	}
}
