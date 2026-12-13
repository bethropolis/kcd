package daemon

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/clipboard"
	"github.com/bethropolis/kcd/internal/plugins/share"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// clipboardTestEnv wires a handler with a real (pipe-connected) device so
// plugin sends land on the peer end of the pipe.
type clipboardTestEnv struct {
	handler *ipc.Handler
	plugins *plugin.Registry
	dev     *device.Device
	peer    *transport.Conn
	cache   string
	cancel  context.CancelFunc
	link    *stubPayloadLink
}

// stubPayloadLink fakes the sidechannel: PrepareSend returns a sender
// whose Send blocks until Release is called, simulating a phone that
// connects slowly; the test releases it after reading the invitation.
type stubPayloadLink struct {
	release chan struct{}
	once    sync.Once
}

// Release unblocks the stub sender exactly once.
func (s *stubPayloadLink) Release() {
	s.once.Do(func() { close(s.release) })
}

func (s *stubPayloadLink) PrepareSend(context.Context, string, int64) (transport.PayloadSender, error) {
	return &stubPayloadSender{link: s}, nil
}

func (s *stubPayloadLink) Receive(context.Context, *protocol.TransferInfo, int64, string, transport.ReceiveOptions) (int64, error) {
	return 0, nil
}

type stubPayloadSender struct {
	link *stubPayloadLink
}

func (s *stubPayloadSender) TransferInfo() *protocol.TransferInfo {
	return &protocol.TransferInfo{Port: 9999}
}

func (s *stubPayloadSender) Send(context.Context, func(int64, int64)) error {
	<-s.link.release
	return nil
}

func (s *stubPayloadSender) Close() error {
	s.link.Release()
	return nil
}

func writeToolShim(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// shimClipboardTools installs fake clipboard tools for the host OS and
// returns nothing; clipboard backend probing then picks the shimmed
// backend. mode is "image", "text", or "empty" (no text and no image).
func shimClipboardTools(t *testing.T, mode string) {
	t.Helper()
	dir := t.TempDir()
	switch runtime.GOOS {
	case "darwin":
		pbpasteScript := "#!/bin/sh\nprintf 'hello from clipboard'\n"
		clipboardInfo := "«class PNGf», 123 bytes"
		if mode == "image" {
			pbpasteScript = "#!/bin/sh\nexit 0\n"
		}
		if mode == "empty" {
			pbpasteScript = "#!/bin/sh\nexit 0\n"
			clipboardInfo = "«class utf8», 0 bytes"
		}
		writeToolShim(t, dir, "pbpaste", pbpasteScript)
		writeToolShim(t, dir, "pbcopy", "#!/bin/sh\nexit 0\n")
		writeToolShim(t, dir, "osascript", "#!/bin/sh\n"+
			"for a in \"$@\"; do\n"+
			"  if [ \"$a\" = \"clipboard info\" ]; then printf '"+clipboardInfo+"\\n'; exit 0; fi\n"+
			"done\n"+
			"for last; do :; done\n"+
			"printf 'fake-png-bytes' > \"$last\"\n")
	default: // linux Wayland
		rtDir := t.TempDir()
		sockPath := filepath.Join(rtDir, "wayland-1")
		ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		t.Setenv("XDG_RUNTIME_DIR", rtDir)
		t.Setenv("WAYLAND_DISPLAY", "wayland-1")
		switch mode {
		case "image":
			writeToolShim(t, dir, "wl-paste", "#!/bin/sh\ncase \"$1\" in\n  --list-types) printf 'image/png\\n' ;;\n  --type) printf 'fake-png-bytes' ;;\n  *) echo 'no suitable type' >&2; exit 1 ;;\nesac\n")
		case "empty":
			writeToolShim(t, dir, "wl-paste", "#!/bin/sh\ncase \"$1\" in\n  --list-types) printf '' ;;\n  *) printf '' ;;\nesac\n")
		default:
			writeToolShim(t, dir, "wl-paste", "#!/bin/sh\ncase \"$1\" in\n  --list-types) printf 'text/plain;charset=utf-8\\n' ;;\n  *) printf 'hello from clipboard' ;;\nesac\n")
		}
		writeToolShim(t, dir, "wl-copy", "#!/bin/sh\nexit 0\n")
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func newClipboardTestEnv(t *testing.T, mode string, withShare bool) *clipboardTestEnv {
	t.Helper()
	shimClipboardTools(t, mode)
	cacheHome := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cacheHome)

	logger := log.Nop()
	plugins := plugin.NewRegistry(logger)
	plugins.Register(clipboard.NewClipboardPlugin(nil, logger, false))
	if withShare {
		cfg := config.Defaults().Share
		cfg.AcceptTimeoutSecs = 1
		plugins.Register(share.NewSharePlugin(t.TempDir(), cfg, nil, nil, logger))
	}
	devices := device.NewRegistry(events.NewBus(logger))
	dev := device.NewDevice("testdevice", "Phone", "phone", logger)
	dev.SetState(device.StatePaired)
	devices.Add(dev)

	handler := ipc.NewHandler(nil, nil, nil)
	registerClipboardRoutes(handler, devices, plugins)

	left, right := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	link := &stubPayloadLink{release: make(chan struct{})}
	devConn := transport.NewBluetoothConn(left, "54:21:A9:E3:7D:18", nil)
	devConn.SetPayloadLink(link)
	dev.Connect(ctx,
		devConn,
		func(context.Context, *device.Device, *protocol.Packet) bool { return true },
		func(*device.Device) {}, func(*device.Device, uint64) {})
	env := &clipboardTestEnv{
		handler: handler,
		plugins: plugins,
		dev:     dev,
		peer:    transport.NewBluetoothConn(right, "11:22:33:44:55:66", nil),
		cache:   filepath.Join(cacheHome, "kcd", "clipboard"),
		cancel:  cancel,
		link:    link,
	}
	t.Cleanup(func() {
		cancel()
		_ = left.Close()
		_ = right.Close()
	})
	return env
}

func (e *clipboardTestEnv) push(t *testing.T) ipc.Response {
	t.Helper()
	payload, err := json.Marshal(ipc.DevicePayload{DeviceID: e.dev.ID()})
	if err != nil {
		t.Fatal(err)
	}
	return e.handler.HandleRequest(ipc.Request{Command: ipc.CmdClipboardPush, Payload: payload})
}

func (e *clipboardTestEnv) waitCacheEmpty(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		entries, err := os.ReadDir(e.cache)
		if err == nil && len(entries) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	entries, _ := os.ReadDir(e.cache)
	t.Fatalf("clipboard temp dir not empty after transfer: %v", entries)
}

func TestClipboardPushImageSendsSharePacket(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("clipboard tools shimmed for darwin/linux only")
	}
	env := newClipboardTestEnv(t, "image", true)

	resp := env.push(t)
	if !resp.OK {
		t.Fatalf("image push failed: code=%q error=%q", resp.Code, resp.Error)
	}
	var result ipc.ClipboardPushResponse
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Kind != "image" || !strings.HasPrefix(result.File, "clipboard-") || !strings.HasSuffix(result.File, ".png") {
		t.Fatalf("push result = %+v, want image clipboard-*.png", result)
	}
	if result.DeviceID != "testdevice" || result.DeviceName != "Phone" {
		t.Fatalf("push result device = %q/%q, want testdevice/Phone", result.DeviceID, result.DeviceName)
	}

	_ = env.peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	pkt, err := env.peer.ReadPacketBounded(protocol.MaxPacketSize)
	if err != nil {
		t.Fatalf("read share packet: %v", err)
	}
	defer protocol.ReleasePacket(pkt)
	if pkt.Type != "kdeconnect.share.request" {
		t.Fatalf("packet type = %q, want kdeconnect.share.request", pkt.Type)
	}
	var body share.ShareBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Filename != result.File {
		t.Fatalf("share filename = %q, want %q", body.Filename, result.File)
	}
	// Release the fake phone connection; the transfer goroutine ends and
	// its completion hook removes the temp file.
	env.link.Release()
	env.waitCacheEmpty(t)
}

func TestClipboardPushShareDisabledRemovesImage(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("clipboard tools shimmed for darwin/linux only")
	}
	env := newClipboardTestEnv(t, "image", false)

	resp := env.push(t)
	if resp.OK || resp.Code != ipc.CodePluginDisabled {
		t.Fatalf("response = %+v, want plugin_disabled", resp)
	}
	env.waitCacheEmpty(t)
}

func TestClipboardPushShareDisabledForDeviceRemovesImage(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("clipboard tools shimmed for darwin/linux only")
	}
	env := newClipboardTestEnv(t, "image", true)
	env.plugins.SetDevicePluginPolicy(func(deviceID, pluginName string) bool {
		return deviceID != "testdevice" || pluginName != "Share"
	})

	resp := env.push(t)
	if resp.OK || resp.Code != ipc.CodePluginDisabledDevice {
		t.Fatalf("response = %+v, want plugin_disabled_for_device", resp)
	}
	env.waitCacheEmpty(t)
}

func TestClipboardPushTextReturnsData(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("clipboard tools shimmed for darwin/linux only")
	}
	env := newClipboardTestEnv(t, "text", true)

	resp := env.push(t)
	if !resp.OK {
		t.Fatalf("text push failed: code=%q error=%q", resp.Code, resp.Error)
	}
	var result ipc.ClipboardPushResponse
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Kind != "text" {
		t.Fatalf("push result = %+v, want kind text", result)
	}
	if result.DeviceID != "testdevice" || result.DeviceName != "Phone" {
		t.Fatalf("push result device = %q/%q, want testdevice/Phone", result.DeviceID, result.DeviceName)
	}
	if result.File != "" {
		t.Fatalf("push result file = %q, want empty", result.File)
	}
	_ = env.peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	pkt, err := env.peer.ReadPacketBounded(protocol.MaxPacketSize)
	if err != nil {
		t.Fatalf("read clipboard packet: %v", err)
	}
	defer protocol.ReleasePacket(pkt)
	if pkt.Type != "kdeconnect.clipboard" {
		t.Fatalf("packet type = %q, want kdeconnect.clipboard", pkt.Type)
	}
}

func TestClipboardPushEmptyClipboard(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("clipboard tools shimmed for darwin/linux only")
	}
	env := newClipboardTestEnv(t, "empty", true)

	resp := env.push(t)
	if !resp.OK {
		t.Fatalf("empty push failed: code=%q error=%q", resp.Code, resp.Error)
	}
	var result ipc.ClipboardPushResponse
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Kind != "none" {
		t.Fatalf("push result = %+v, want kind none", result)
	}
	if result.DeviceID != "testdevice" || result.DeviceName != "Phone" {
		t.Fatalf("push result device = %q/%q, want testdevice/Phone", result.DeviceID, result.DeviceName)
	}
	if result.File != "" {
		t.Fatalf("push result file = %q, want empty", result.File)
	}
}
