package sftp

import (
	"context"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/testutil"
)

func TestRequestMountRefusesUnpairedDevice(t *testing.T) {
	p := NewSftpPlugin(config.SFTPConfig{}, nil, log.Nop())
	dev := testutil.NewFakeSender("phone")
	dev.SetState(device.StateUnpaired)

	if err := p.RequestMount(dev); err == nil || !strings.Contains(err.Error(), "not paired") {
		t.Fatalf("RequestMount error = %v, want a not-paired error", err)
	}
	if got := len(dev.Sent()); got != 0 {
		t.Fatalf("sent %d packets to an unpaired device, want 0", got)
	}
}

func TestRequestAndMountRefusesUnpairedDevice(t *testing.T) {
	p := NewSftpPlugin(config.SFTPConfig{}, nil, log.Nop())
	dev := testutil.NewFakeSender("phone")
	dev.SetState(device.StateUnpaired)

	if _, err := p.RequestAndMount(context.Background(), dev, false); err == nil || !strings.Contains(err.Error(), "not paired") {
		t.Fatalf("RequestAndMount error = %v, want a not-paired error", err)
	}
	if got := len(dev.Sent()); got != 0 {
		t.Fatalf("sent %d packets to an unpaired device, want 0", got)
	}
}

func TestMountWithBodyRefusesUnpairedDevice(t *testing.T) {
	p := newTestPlugin(t, t.TempDir())
	dev := testutil.NewFakeSender("phone")
	dev.SetState(device.StateUnpaired)
	body := SftpBody{IP: "192.0.2.2", Port: "1739", User: "u0_a1", Password: "secret", Path: "/storage"}

	if _, err := p.mountWithBodyNamed(context.Background(), dev, body, "", false); err == nil || !strings.Contains(err.Error(), "unpaired") {
		t.Fatalf("mountWithBodyNamed error = %v, want an unpaired-device error", err)
	}
}

func TestHandleIgnoresCredentialsFromUnpairedDevice(t *testing.T) {
	p := NewSftpPlugin(config.SFTPConfig{}, nil, log.Nop())
	dev := testutil.NewFakeSender("phone")
	dev.SetState(device.StateUnpaired)
	body := SftpBody{IP: "192.0.2.2", Port: "1739", User: "u0_a1", Password: "secret", Path: "/storage"}
	pkt, err := protocol.NewPacket("kdeconnect.sftp", body)
	if err != nil {
		t.Fatal(err)
	}

	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.lastBody[dev.ID()]; ok {
		t.Fatal("credentials from an unpaired device were cached")
	}
}
