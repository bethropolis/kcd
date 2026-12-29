package share

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/testutil"
	"github.com/bethropolis/kcd/internal/transport"
)

func TestSharePlugin_SideChannelRoundTrip(t *testing.T) {
	logger := log.NewTest(t)
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "source.bin")
	destPath := filepath.Join(dir, "dest.bin")

	content := []byte("this is a test file for side-channel streaming!")
	if err := os.WriteFile(sourcePath, content, 0644); err != nil {
		t.Fatalf("failed to write source: %v", err)
	}

	tlsCert, err := cert.GenerateSelfSigned("test_device_share")
	if err != nil {
		t.Fatalf("failed to generate cert: %v", err)
	}
	tlsConfig := &tls.Config{
		Certificates:       []tls.Certificate{*tlsCert},
		InsecureSkipVerify: true,
		ClientAuth:         tls.RequireAnyClientCert,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	leaf, err := x509.ParseCertificate(tlsCert.Certificate[0])
	if err != nil {
		t.Fatalf("failed to parse test cert: %v", err)
	}
	fp := cert.Fingerprint(leaf)

	cfg := config.ShareConfig{}
	cfg.Defaults()
	ln, port, err := transport.ListenSidechannel(ctx, cfg.PortMin, cfg.PortMax)
	if err != nil {
		t.Fatalf("ListenSideChannel failed: %v", err)
	}
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- transport.AcceptAndSend(ln, sourcePath, tlsConfig, "test_device_share", fp, 2*time.Second, func(c, t int64) {}, logger, cfg.PortMin, cfg.PortMax)
	}()

	err = ReceiveSideChannel(ctx, net.ParseIP("127.0.0.1"), port, int64(len(content)), destPath, tlsConfig, fp, nil, logger)
	if err != nil {
		t.Fatalf("ReceiveSideChannel failed: %v", err)
	}

	// Join the server goroutine before returning: it holds the zaptest
	// logger, which panics on use after the test completes.
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatalf("AcceptAndSend failed: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for side-channel server to finish")
	}

	got, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("failed to read dest: %v", err)
	}

	if string(got) != string(content) {
		t.Errorf("content mismatch")
	}
}

func TestSharePlugin_SideChannelRejectsWrongFingerprint(t *testing.T) {
	logger := log.NewTest(t)
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "source.bin")
	destPath := filepath.Join(dir, "dest.bin")

	content := []byte("fingerprint mismatch test")
	if err := os.WriteFile(sourcePath, content, 0644); err != nil {
		t.Fatalf("failed to write source: %v", err)
	}

	tlsCert, err := cert.GenerateSelfSigned("test_device_share")
	if err != nil {
		t.Fatalf("failed to generate cert: %v", err)
	}
	tlsConfig := &tls.Config{
		Certificates:       []tls.Certificate{*tlsCert},
		InsecureSkipVerify: true,
		ClientAuth:         tls.RequireAnyClientCert,
	}
	leaf, err := x509.ParseCertificate(tlsCert.Certificate[0])
	if err != nil {
		t.Fatalf("failed to parse test cert: %v", err)
	}
	fp := cert.Fingerprint(leaf)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg := config.ShareConfig{}
	cfg.Defaults()
	// Isolate from the round-trip test's ports: both bind from PortMin
	// upward, and a lingering listener would otherwise collide.
	cfg.PortMin = 1762
	cfg.PortMax = 1764
	ln, port, err := transport.ListenSidechannel(ctx, cfg.PortMin, cfg.PortMax)
	if err != nil {
		t.Fatalf("ListenSideChannel failed: %v", err)
	}
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- transport.AcceptAndSend(ln, sourcePath, tlsConfig, "test_device_share", fp, 2*time.Second, nil, logger, cfg.PortMin, cfg.PortMax)
	}()

	// Dial with a wrong expected fingerprint: the receiver must refuse
	// before writing anything.
	err = ReceiveSideChannel(ctx, net.ParseIP("127.0.0.1"), port, int64(len(content)), destPath, tlsConfig, strings.Repeat("0", 64), nil, logger)
	if err == nil || !strings.Contains(err.Error(), "verification failed") {
		t.Fatalf("expected fingerprint verification failure, got: %v", err)
	}

	// Join the server goroutine before returning: it holds the zaptest
	// logger, which panics on use after the test completes. The server
	// side is expected to fail streaming to the aborted client — any
	// outcome is fine; the assertion above is on the receiver side.
	select {
	case <-serverDone:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for side-channel server to finish")
	}
}

func TestSendTextAndURL(t *testing.T) {
	p := NewSharePlugin(t.TempDir(), config.ShareConfig{}, nil, nil, log.Nop())
	dev := testutil.NewFakeSender("dev1")

	if err := p.SendText(context.Background(), dev, "hello clipboard"); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	if len(dev.Sent()) != 1 {
		t.Fatalf("expected 1 packet sent, got %d", len(dev.Sent()))
	}
	pkt := dev.Sent()[0]
	if pkt.Type != "kdeconnect.share.request" {
		t.Errorf("type = %q, want kdeconnect.share.request", pkt.Type)
	}

	if err := p.SendURL(context.Background(), dev, "https://example.com"); err != nil {
		t.Fatalf("SendURL: %v", err)
	}
	if len(dev.Sent()) != 2 {
		t.Fatalf("expected 2 packets sent, got %d", len(dev.Sent()))
	}
}

func sharePacket(t *testing.T, filename string) *protocol.Packet {
	t.Helper()
	pkt, err := protocol.NewPacket("kdeconnect.share.request", map[string]string{"filename": filename})
	if err != nil {
		t.Fatal(err)
	}
	pkt.PayloadSize = 1
	pkt.PayloadTransferInfo = &protocol.TransferInfo{Port: 1}
	return pkt
}

func TestOverwriteDoesNotCreatePlaceholder(t *testing.T) {
	dir := t.TempDir()
	p := NewSharePlugin(dir, config.ShareConfig{Overwrite: true, MaxFileSize: 1 << 20}, nil, nil, log.Nop())
	dev := testutil.NewFakeSender("phone")

	if err := p.Handle(context.Background(), dev, sharePacket(t, "photo.jpg")); err == nil {
		t.Fatal("expected the missing remote IP error")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("overwrite left files behind: %v", entries)
	}
}

func TestFailedReceiveRemovesPlaceholder(t *testing.T) {
	dir := t.TempDir()
	p := NewSharePlugin(dir, config.ShareConfig{MaxFileSize: 1 << 20}, nil, nil, log.Nop())
	dev := testutil.NewFakeSender("phone")

	if err := p.Handle(context.Background(), dev, sharePacket(t, "photo.jpg")); err == nil {
		t.Fatal("expected the missing remote IP error")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed receive left files behind: %v", entries)
	}
}

func TestSharedTextIsNotLogged(t *testing.T) {
	logger, logs := log.Observe()
	p := NewSharePlugin(t.TempDir(), config.ShareConfig{MaxFileSize: 1 << 20}, nil, nil, logger)
	dev := testutil.NewFakeSender("phone")
	pkt, err := protocol.NewPacket("kdeconnect.share.request", map[string]string{"text": "private clipboard text"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}
	for _, line := range logs() {
		if strings.Contains(line, "private clipboard text") {
			t.Fatalf("shared text leaked into logs: %q", line)
		}
	}
}

func TestHandleShareUpdate(t *testing.T) {
	p := NewSharePlugin(t.TempDir(), config.ShareConfig{}, nil, nil, log.Nop())
	dev := testutil.NewFakeSender("dev1")

	pkt, err := protocol.NewPacket("kdeconnect.share.request.update", map[string]any{"numberOfFiles": 3})
	if err != nil {
		t.Fatalf("NewPacket: %v", err)
	}
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle update failed: %v", err)
	}
}

func TestShareReceiveSemaphoreRejectsWhenFull(t *testing.T) {
	dir := t.TempDir()
	cfg := config.ShareConfig{}
	cfg.Defaults()
	p := NewSharePlugin(dir, cfg, nil, nil, log.Nop())
	for range maxConcurrentShareReceives {
		p.receiveSem <- struct{}{}
	}
	dev := testutil.NewFakeSender("dev1")
	dev.IP = net.ParseIP("192.168.1.42")

	pkt, err := protocol.NewPacket("kdeconnect.share.request", ShareBody{Filename: "x.bin"})
	if err != nil {
		t.Fatal(err)
	}
	pkt.PayloadSize = 10
	pkt.PayloadTransferInfo = &protocol.TransferInfo{Port: 9999}

	err = p.Handle(context.Background(), dev, pkt)
	if err == nil || !strings.Contains(err.Error(), "too many concurrent receives") {
		t.Fatalf("Handle with full semaphore = %v, want concurrency rejection", err)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("rejected receive left placeholder files: %v", entries)
	}
}

func TestShareDisconnectCancelsTrackedReceives(t *testing.T) {
	p := NewSharePlugin(t.TempDir(), config.ShareConfig{}, nil, nil, log.Nop())
	ctx, cancel := context.WithCancel(context.Background())
	_ = p.trackReceive("dev1", cancel)
	dev := testutil.NewFakeSender("dev1")
	p.OnDisconnect(dev)
	select {
	case <-ctx.Done():
	default:
		t.Fatal("receive context not cancelled on disconnect")
	}
}

func TestShareURLOpenUsesConfiguredOpenCommand(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "invoked")
	script := filepath.Join(dir, "opener.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$@\" >> "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.ShareConfig{URLAction: "open", OpenCommand: script}
	p := NewSharePlugin(dir, cfg, nil, nil, log.Nop())
	dev := testutil.NewFakeSender("dev1")

	pkt, err := protocol.NewPacket("kdeconnect.share.request", ShareBody{Url: "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("configured OpenCommand was not invoked for https URL")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
