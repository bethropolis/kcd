package macbridge

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestJobQueueFIFO(t *testing.T) {
	queue := newJobQueue(8, nil)
	var got []int
	queue.post(func() { got = append(got, 1) })
	queue.post(func() { got = append(got, 2) })
	queue.post(func() { got = append(got, 3) })
	queue.drain()
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("drain order = %v, want [1 2 3]", got)
	}
}

func TestJobQueueSchedulesOnce(t *testing.T) {
	wakes := make(chan struct{}, 8)
	queue := newJobQueue(8, func() error {
		wakes <- struct{}{}
		return nil
	})
	for i := 0; i < 3; i++ {
		if err := queue.post(func() {}); err != nil {
			t.Fatal(err)
		}
	}
	if len(wakes) != 1 {
		t.Fatalf("wake calls = %d, want 1", len(wakes))
	}
	queue.drain()
	<-wakes
	if err := queue.post(func() {}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wakes:
	case <-time.After(time.Second):
		t.Fatal("second batch did not wake the owner")
	}
}

func TestJobQueueOverflow(t *testing.T) {
	queue := newJobQueue(2, nil)
	if err := queue.post(func() {}); err != nil {
		t.Fatal(err)
	}
	if err := queue.post(func() {}); err != nil {
		t.Fatal(err)
	}
	if err := queue.post(func() {}); !errors.Is(err, ErrQueueOverflow) {
		t.Fatalf("third post = %v, want ErrQueueOverflow", err)
	}
}

func TestJobQueueClosed(t *testing.T) {
	queue := newJobQueue(2, nil)
	queue.close()
	queue.close()
	if err := queue.post(func() {}); !errors.Is(err, ErrBridgeClosed) {
		t.Fatalf("post after close = %v, want ErrBridgeClosed", err)
	}
	if err := queue.postWait(context.Background(), func() {}); !errors.Is(err, ErrBridgeClosed) {
		t.Fatalf("postWait after close = %v, want ErrBridgeClosed", err)
	}
}

func TestJobQueuePostWaitCancelLeavesJobQueued(t *testing.T) {
	queue := newJobQueue(4, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	var mu sync.Mutex
	if err := queue.postWait(ctx, func() {
		mu.Lock()
		ran = true
		mu.Unlock()
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("postWait = %v, want context.Canceled", err)
	}
	queue.drain()
	mu.Lock()
	defer mu.Unlock()
	if !ran {
		t.Fatal("canceled wait did not leave the idempotent job queued")
	}
}

func TestJobQueueCloseUnblocksWait(t *testing.T) {
	queue := newJobQueue(4, nil)
	block := make(chan struct{})
	started := make(chan struct{})
	queue.post(func() {
		close(started)
		<-block
	})
	go queue.drain()
	<-started

	waiter := make(chan error, 1)
	go func() {
		waiter <- queue.postWait(context.Background(), func() {})
	}()
	queue.close()
	select {
	case err := <-waiter:
		if !errors.Is(err, ErrBridgeClosed) {
			t.Fatalf("postWait after close = %v, want ErrBridgeClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("postWait did not unblock on close")
	}
	close(block)
}

func TestCallbackTableDispatchCopiesAndCloses(t *testing.T) {
	table := newCallbackTable()
	var got []byte
	if err := table.register(7, func(data []byte) {
		got = data
		data[0] = 'X'
	}); err != nil {
		t.Fatal(err)
	}
	source := []byte("abcd")
	if !table.dispatch(7, source) {
		t.Fatal("dispatch did not find the callback")
	}
	if string(source) != "abcd" {
		t.Fatalf("source mutated through callback: %q", source)
	}
	if string(got) != "Xbcd" {
		t.Fatalf("callback data = %q", got)
	}
	table.unregister(7)
	if table.dispatch(7, source) {
		t.Fatal("dispatch found an unregistered callback")
	}
	if err := table.register(8, func([]byte) {}); err != nil {
		t.Fatal(err)
	}
	table.close()
	if table.dispatch(8, source) {
		t.Fatal("dispatch reached a closed table")
	}
	if err := table.register(9, func([]byte) {}); !errors.Is(err, ErrBridgeClosed) {
		t.Fatalf("register after close = %v, want ErrBridgeClosed", err)
	}
}

func TestLifecycleStartStop(t *testing.T) {
	var lifecycle Lifecycle
	if lifecycle.Running() {
		t.Fatal("lifecycle reports running before start")
	}
	if err := lifecycle.Start(); err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.Start(); err != nil {
		t.Fatal(err)
	}
	if !lifecycle.Running() {
		t.Fatal("lifecycle not running after start")
	}
	lifecycle.Stop()
	lifecycle.Stop()
	if lifecycle.Running() || !lifecycle.Closed() {
		t.Fatal("lifecycle did not stop idempotently")
	}
	if err := lifecycle.Start(); !errors.Is(err, ErrBridgeClosed) {
		t.Fatalf("start after stop = %v, want ErrBridgeClosed", err)
	}
}
