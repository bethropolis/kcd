package bluetooth

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

type slowReadConn struct {
	net.Conn
	delay time.Duration
}

func (c *slowReadConn) Read(p []byte) (int, error) {
	time.Sleep(c.delay)
	return c.Conn.Read(p)
}

func TestResearchSlowLinkQueueFull(t *testing.T) {
	left, right := net.Pipe()
	a := NewMux(left)
	b := NewMux(&slowReadConn{Conn: right, delay: 2 * time.Millisecond})
	defer a.Close()
	defer b.Close()
	ca, err := a.OpenChannel()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cb, err := b.WaitChannel(ctx, ca.ID())
	if err != nil {
		t.Fatal(err)
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_, _ = io.Copy(io.Discard, cb)
	}()
	data := make([]byte, 4<<20)
	start := time.Now()
	n, err := ca.Write(data)
	t.Logf("wrote=%d err=%v elapsed=%v", n, err, time.Since(start))
	if err != nil {
		t.Logf("slow-link write failed at %d bytes: %v", n, err)
	}
	_ = ca.Close()
	_ = cb.Close()
	<-readDone
}
