package bluetooth

import (
	"io"
	"net"
	"testing"
	"time"
)

func newResearchMuxPair(b *testing.B) (*Mux, *Mux) {
	b.Helper()
	left, right := net.Pipe()
	a := NewMux(left)
	bb := NewMux(right)
	b.Cleanup(func() {
		_ = a.Close()
		_ = bb.Close()
	})
	return a, bb
}

func benchmarkMuxStream(b *testing.B, size int) {
	b.Helper()
	a, peer := newResearchMuxPair(b)
	ca := a.DefaultChannel()
	cb := peer.DefaultChannel()
	if ca == nil || cb == nil {
		b.Fatal("default channel missing")
	}
	deadline := time.Now().Add(2 * time.Minute)
	ca.SetWriteDeadline(deadline)
	cb.SetReadDeadline(deadline)
	buf := make([]byte, size)
	rbuf := make([]byte, size)
	errCh := make(chan error, 1)
	go func() {
		for i := 0; i < b.N; i++ {
			if _, err := io.ReadFull(cb, rbuf); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- nil
	}()
	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ca.Write(buf); err != nil {
			b.Fatal(err)
		}
	}
	if err := <-errCh; err != nil {
		b.Fatal(err)
	}
}

func BenchmarkResearchMuxStream4K(b *testing.B)  { benchmarkMuxStream(b, 4096) }
func BenchmarkResearchMuxStream64K(b *testing.B) { benchmarkMuxStream(b, 64*1024) }

func benchmarkMuxStreamNoDeadline(b *testing.B, size int) {
	b.Helper()
	a, peer := newResearchMuxPair(b)
	ca := a.DefaultChannel()
	cb := peer.DefaultChannel()
	if ca == nil || cb == nil {
		b.Fatal("default channel missing")
	}
	buf := make([]byte, size)
	rbuf := make([]byte, size)
	errCh := make(chan error, 1)
	go func() {
		for i := 0; i < b.N; i++ {
			if _, err := io.ReadFull(cb, rbuf); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- nil
	}()
	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ca.Write(buf); err != nil {
			b.Fatal(err)
		}
	}
	if err := <-errCh; err != nil {
		b.Fatal(err)
	}
}

func BenchmarkResearchMuxStream4KNoDeadline(b *testing.B) {
	benchmarkMuxStreamNoDeadline(b, 4096)
}
func BenchmarkResearchMuxStream64KNoDeadline(b *testing.B) {
	benchmarkMuxStreamNoDeadline(b, 64*1024)
}
