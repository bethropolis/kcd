package mpris

import "testing"

func TestCloseStopsTelephonyAndPollers(t *testing.T) {
	p := &MPRISPlugin{}
	telephony := make(chan struct{})
	p.telephonyCancel = func() { close(telephony) }
	playing := make(chan struct{})
	p.pollCancel = func() { close(playing) }
	remote := make(chan struct{})
	p.remotePollCancel = func() { close(remote) }

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	for name, ch := range map[string]<-chan struct{}{
		"telephony": telephony,
		"playing":   playing,
		"remote":    remote,
	} {
		select {
		case <-ch:
		default:
			t.Errorf("%s poller was not cancelled", name)
		}
	}
	p.mu.Lock()
	if p.pollCancel != nil || p.remotePollCancel != nil {
		t.Error("poll cancel handles not cleared")
	}
	p.mu.Unlock()
}
