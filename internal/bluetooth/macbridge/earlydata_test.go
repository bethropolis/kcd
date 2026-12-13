package macbridge

import (
	"errors"
	"testing"
)

func TestEarlyDataRoundTrip(t *testing.T) {
	e := newEarlyData(16)
	if err := e.Add(1, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := e.Add(1, []byte("def")); err != nil {
		t.Fatal(err)
	}
	if got := e.Len(1); got != 6 {
		t.Fatalf("Len = %d, want 6", got)
	}
	if got := string(e.Take(1)); got != "abcdef" {
		t.Fatalf("Take = %q, want abcdef", got)
	}
	if got := e.Len(1); got != 0 {
		t.Fatalf("Len after Take = %d, want 0", got)
	}
}

func TestEarlyDataIsPerChannel(t *testing.T) {
	e := newEarlyData(16)
	if err := e.Add(1, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := e.Add(2, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if got := string(e.Take(2)); got != "two" {
		t.Fatalf("Take(2) = %q", got)
	}
	if got := string(e.Take(1)); got != "one" {
		t.Fatalf("Take(1) = %q", got)
	}
}

func TestEarlyDataBoundsPerChannel(t *testing.T) {
	e := newEarlyData(4)
	if err := e.Add(1, []byte("abcd")); err != nil {
		t.Fatal(err)
	}
	if err := e.Add(1, []byte("e")); !errors.Is(err, ErrQueueOverflow) {
		t.Fatalf("Add over limit = %v, want ErrQueueOverflow", err)
	}
	if got := string(e.Take(1)); got != "abcd" {
		t.Fatalf("buffer changed after rejected add: %q", got)
	}
}

func TestEarlyDataDrop(t *testing.T) {
	e := newEarlyData(16)
	if err := e.Add(1, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	e.Drop(1)
	if got := e.Len(1); got != 0 {
		t.Fatalf("Len after Drop = %d, want 0", got)
	}
}
