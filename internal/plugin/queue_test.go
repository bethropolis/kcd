package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func TestEnqueueByteBudgetDropsOversizedBurst(t *testing.T) {
	reg := NewRegistry(log.Nop())
	block := make(chan struct{})
	started := make(chan struct{}, 1)
	handled := make(chan struct{}, 8)
	reg.Register(&mockPlugin{
		name:          "slow",
		incomingTypes: []string{"test.slow"},
		timeout:       10 * time.Second,
		handle: func(ctx context.Context, _ device.Peer, _ *protocol.Packet) error {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-block:
			case <-ctx.Done():
				return ctx.Err()
			}
			handled <- struct{}{}
			return nil
		},
	})
	dev := &mockSender{id: "dev1"}

	enqueue := func(bodyBytes int) {
		pkt := protocol.AcquirePacket()
		pkt.Type = "test.slow"
		pkt.Body = json.RawMessage(make([]byte, bodyBytes))
		if reg.Enqueue(context.Background(), dev, pkt) {
			t.Fatalf("Enqueue(%d bytes) returned caller-owns=true, want false", bodyBytes)
		}
	}

	half := dispatchQueueMaxBytes / 2
	enqueue(half) // in flight, blocks the worker
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first packet never reached handler")
	}
	enqueue(half) // queued (4 MiB)
	enqueue(half) // queued (8 MiB total: exactly at budget)
	enqueue(1)    // over budget: dropped without reaching the handler

	close(block)
	for i := 0; i < 3; i++ {
		select {
		case <-handled:
		case <-time.After(2 * time.Second):
			t.Fatalf("handled %d packets, want 3", i)
		}
	}
	select {
	case <-handled:
		t.Fatal("over-budget packet reached handler")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestCloseDeviceBoundsGateMaps(t *testing.T) {
	reg := NewRegistry(log.Nop())
	for i := 0; i < maxClosedDevices+100; i++ {
		id := fmt.Sprintf("dev-%d", i)
		reg.OpenDevice(id, 1)
		if !reg.CloseDevice(id, 1) {
			t.Fatalf("CloseDevice(%s) = false, want true", id)
		}
	}
	reg.dispatchMu.Lock()
	closedLen := len(reg.closed)
	genLen := len(reg.generations)
	reg.dispatchMu.Unlock()
	if closedLen > maxClosedDevices {
		t.Errorf("closed map = %d entries, want <= %d", closedLen, maxClosedDevices)
	}
	if genLen != 0 {
		t.Errorf("generations map = %d entries after closes, want 0", genLen)
	}
}
