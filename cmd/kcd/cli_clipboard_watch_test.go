package main

import (
	"context"
	"testing"
	"time"
)

func TestWatchClipboardChangesPushesOnlyChanges(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ticks := make(chan time.Time)
	reads := []string{"baseline", "baseline", "changed"}
	readIndex := 0
	read := func(context.Context) (string, error) {
		value := reads[readIndex]
		readIndex++
		return value, nil
	}
	pushed := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- watchClipboardChanges(ctx, ticks, read, func(context.Context) error {
			pushed <- struct{}{}
			return nil
		})
	}()
	ticks <- time.Now()
	ticks <- time.Now()
	select {
	case <-pushed:
	case <-time.After(time.Second):
		t.Fatal("changed clipboard was not pushed")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("watch did not stop after cancellation")
	}
	if readIndex != len(reads) {
		t.Fatalf("read %d values, want %d", readIndex, len(reads))
	}
}
