package bluetooth

import (
	"errors"
	"net"
	"testing"
	"time"
)

func TestResearchTimerPoolRepeatedTimeouts(t *testing.T) {
	m := &Mux{done: make(chan struct{})}
	defer close(m.done)
	ch := newChannel(m, DefaultChannelID)
	buf := make([]byte, 1)
	for i := 0; i < 250; i++ {
		ch.SetReadDeadline(time.Now().Add(time.Millisecond))
		if _, err := ch.Read(buf); err == nil {
			t.Fatal("expected timeout")
		} else {
			var ne net.Error
			if !errors.As(err, &ne) || !ne.Timeout() {
				t.Fatalf("read %d: %v, want timeout", i, err)
			}
		}
	}
}
