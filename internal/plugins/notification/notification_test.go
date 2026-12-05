package notification

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func TestNotificationHandlerLeasesAreReferenceCounted(t *testing.T) {
	p := &NotificationPlugin{}
	releaseFirst := p.AcquireNotificationHandler()
	releaseSecond := p.AcquireNotificationHandler()
	if !p.notificationsHandled() {
		t.Fatal("notification handling should suppress popups while a watch owns them")
	}
	releaseFirst()
	if !p.notificationsHandled() {
		t.Fatal("one remaining watch should keep popup suppression active")
	}
	releaseFirst()
	releaseSecond()
	if p.notificationsHandled() {
		t.Fatal("popup suppression should end after every watch releases")
	}
}

func newPlugin(t *testing.T) *NotificationPlugin {
	t.Helper()
	logger := log.NewTest(t)
	bus := events.NewBus(logger)
	cfg := config.NotificationPluginConfig{}
	cfg.Defaults()
	// tlsConfig is nil — icon fetching is skipped in unit tests.
	p := NewNotificationPlugin(cfg, bus, nil, logger)
	p.goos = "linux"
	p.backend = "notify-send"
	t.Cleanup(p.Close)
	// Never touch the real notification daemon from tests.
	p.newExec = func(_ context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(context.Background(), "true")
	}
	return p
}

func TestNotificationPlugin_Handle_Normal(t *testing.T) {
	p := newPlugin(t)
	logger := log.NewTest(t)
	dev := device.NewDevice("dev1", "Test", "phone", logger)

	body := NotificationBody{
		AppName: "TestApp; rm -rf /", // Verify sanitisation doesn't panic.
		Title:   "Hello",
		Text:    "World",
	}
	pkt, _ := protocol.NewPacket("kdeconnect.notification", body)
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}
}

func TestNotificationPlugin_Handle_Cancel(t *testing.T) {
	p := newPlugin(t)
	// Immediate close — no grace debounce for this test.
	p.cfg.CancelGraceMS = 0
	logger := log.NewTest(t)
	dev := device.NewDevice("dev1", "Test", "phone", logger)

	// Store a fake desktop ID so the cancel path can look it up.
	p.notifIDs.Store(p.notifKey(dev.ID(), "notif-abc"), "42")

	body := NotificationBody{
		ID:       "notif-abc",
		IsCancel: true,
	}
	pkt, _ := protocol.NewPacket("kdeconnect.notification", body)
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}

	// Entry should have been removed.
	if _, ok := p.notifIDs.Load(p.notifKey(dev.ID(), "notif-abc")); ok {
		t.Error("expected notifIDs entry to be removed after cancel")
	}
}

func TestNotificationPlugin_Handle_Silent(t *testing.T) {
	p, f := newFakePlugin(t, true)
	logger := log.NewTest(t)
	dev := device.NewDevice("dev1", "Test", "phone", logger)

	sub := p.bus.Subscribe(16, events.TypeNotification)
	defer sub.Close()

	body := NotificationBody{
		ID:      "notif-silent",
		AppName: "SilentApp",
		Title:   "Quiet",
		Silent:  true,
	}
	pkt, _ := protocol.NewPacket("kdeconnect.notification", body)
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}

	// Verify no desktop popup was delivered
	if got := f.lastCall(); got != nil {
		t.Fatalf("popup was delivered for silent notification: %v", got)
	}

	// Verify the event was published on the bus with silent=true
	select {
	case ev := <-sub.C:
		payload, ok := ev.Payload.(map[string]any)
		if !ok {
			t.Fatalf("unexpected payload type: %T", ev.Payload)
		}
		if payload["silent"] != true {
			t.Errorf("expected silent=true in payload, got %v", payload["silent"])
		}
		if payload["id"] != "notif-silent" {
			t.Errorf("expected id=notif-silent, got %v", payload["id"])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for silent notification event")
	}
}

func TestNotificationPlugin_ConversationAndActions(t *testing.T) {
	p, f := newFakePlugin(t, true)
	logger := log.NewTest(t)
	dev := device.NewDevice("dev1", "Test", "phone", logger)

	sub := p.bus.Subscribe(16, events.TypeNotification)
	defer sub.Close()

	body := NotificationBody{
		ID:        "notif-chat",
		AppName:   "Signal",
		Title:     "Dr. Konqi",
		GroupName: "KDE Team",
		Text:      "Last message",
		Actions:   []string{"Reply", "Mark as read"},
		Conversation: []ConversationMessage{
			{Sender: "Alice", Content: "Hello"},
			{Sender: "Bob", Content: "Hi there"},
		},
	}
	pkt, _ := protocol.NewPacket("kdeconnect.notification", body)
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}

	// Verify bus payload contains conversation, actions, and groupName
	select {
	case ev := <-sub.C:
		payload, ok := ev.Payload.(map[string]any)
		if !ok {
			t.Fatalf("unexpected payload type: %T", ev.Payload)
		}
		if payload["groupName"] != "KDE Team" {
			t.Errorf("expected groupName=KDE Team, got %v", payload["groupName"])
		}
		actions, ok := payload["actions"].([]string)
		if !ok || len(actions) != 2 || actions[0] != "Reply" {
			t.Errorf("expected actions [Reply, Mark as read], got %v", payload["actions"])
		}
		conv, ok := payload["conversation"].([]ConversationMessage)
		if !ok || len(conv) != 2 || conv[0].Content != "Hello" {
			t.Errorf("expected conversation with 2 messages, got %v", payload["conversation"])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for notification event")
	}

	// Verify desktop popup received formatted conversation transcript
	var call []string
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if c := f.lastCall(); c != nil {
			call = c
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if call == nil {
		t.Fatal("expected desktop popup invocation, got none")
	}
	bodyText := call[len(call)-1]
	expectedBody := "Alice: Hello\nBob: Hi there"
	if bodyText != expectedBody {
		t.Errorf("popup body text = %q, want %q", bodyText, expectedBody)
	}
}

func TestNotificationPlugin_TriggerAction(t *testing.T) {
	p := newPlugin(t)
	dev := &captureSender{id: "dev1"}

	if err := p.TriggerAction(dev, "notif-99", "Mark as read"); err != nil {
		t.Fatalf("TriggerAction failed: %v", err)
	}

	if len(dev.sent) != 1 {
		t.Fatalf("expected 1 packet sent, got %d", len(dev.sent))
	}
	pkt := dev.sent[0]
	if pkt.Type != "kdeconnect.notification.action" {
		t.Fatalf("packet type = %q, want kdeconnect.notification.action", pkt.Type)
	}
	var body map[string]string
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		t.Fatalf("unmarshal packet body failed: %v", err)
	}
	if body["key"] != "notif-99" {
		t.Errorf("expected key=notif-99, got %q", body["key"])
	}
	if body["action"] != "Mark as read" {
		t.Errorf("expected action=Mark as read, got %q", body["action"])
	}
}

func TestNotificationPlugin_PopupPolicySuppressesDelivery(t *testing.T) {
	p, f := newFakePlugin(t, true)
	p.popups.Enabled = false
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	pkt, _ := protocol.NewPacket("kdeconnect.notification", NotificationBody{
		AppName: "TestApp",
		Title:   "Hello",
		Text:    "World",
	})
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}
	if got := f.lastCall(); got != nil {
		t.Fatalf("popup was delivered while globally disabled: %v", got)
	}
}

func TestNotificationPlugin_NoneBackendSuppressesDelivery(t *testing.T) {
	p, f := newFakePlugin(t, true)
	p.backend = "none"
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	p.sendDesktopNotification(dev.ID(), "TestApp", "id", "Hello", "World", "")
	if got := f.lastCall(); got != nil {
		t.Fatalf("popup was delivered with none backend: %v", got)
	}
}

// fakeNotifier records the notify-send invocations and fakes a print-id.
type fakeNotifier struct {
	mu     sync.Mutex
	calls  [][]string
	nextID int
}

func (f *fakeNotifier) command(name string, args ...string) *exec.Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, append([]string{name}, args...))
	f.nextID++
	id := strconv.Itoa(f.nextID)
	// Simulate notify-send --print-id printing the new desktop id.
	return exec.CommandContext(context.Background(), "sh", "-c", "printf '%s' '"+id+"'")
}

func (f *fakeNotifier) argFor(call int, flag string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, a := range f.calls[call] {
		if a == flag {
			if i+1 < len(f.calls[call]) {
				return f.calls[call][i+1]
			}
		}
	}
	return ""
}

// lastCall returns a copy of the most recent recorded invocation, or nil
// if none has arrived yet. The plugin invokes notify-send from a goroutine
// (Handle must return immediately), so tests must poll this under the lock
// instead of reading f.calls directly.
func (f *fakeNotifier) lastCall() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return nil
	}
	return append([]string(nil), f.calls[len(f.calls)-1]...)
}

func newFakePlugin(t *testing.T, replace bool) (*NotificationPlugin, *fakeNotifier) {
	t.Helper()
	logger := log.NewTest(t)
	bus := events.NewBus(logger)
	cfg := config.NotificationPluginConfig{}
	cfg.Defaults()
	cfg.ReplaceNotifications = replace
	p := NewNotificationPlugin(cfg, bus, nil, logger)
	p.goos = "linux"
	p.backend = "notify-send"
	t.Cleanup(p.Close)
	p.canCloseNotifs = true
	f := &fakeNotifier{}
	p.newExec = func(_ context.Context, name string, args ...string) *exec.Cmd {
		return f.command(name, args...)
	}
	return p, f
}

func TestDarwinNotificationUsesOsascriptArguments(t *testing.T) {
	p, f := newFakePlugin(t, true)
	p.goos = "darwin"
	p.backend = "osascript"
	p.canCloseNotifs = false
	p.sendDesktopNotification("dev1", "Phone", "id", "-title \"quoted\"", "body\n🙂", "icon.png")
	call := f.lastCall()
	if len(call) < 2 || call[0] != "osascript" {
		t.Fatalf("command = %v, want osascript", call)
	}
	if got, want := call[len(call)-2:], []string{"-title \"quoted\"", "body\n🙂"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("notification arguments = %#v, want %#v", got, want)
	}
	if p.canCloseNotifs {
		t.Fatal("Darwin notifications must not enable close/replace IDs")
	}
}

func TestNotificationBackendByOS(t *testing.T) {
	for _, tt := range []struct{ goos, want string }{
		{goos: "darwin", want: "osascript"},
		{goos: "linux", want: "notify-send"},
	} {
		if got := notificationBackend(tt.goos); got != tt.want {
			t.Errorf("notificationBackend(%q) = %q, want %q", tt.goos, got, tt.want)
		}
	}
}

func TestNotificationPlugin_ReplaceByID(t *testing.T) {
	p, f := newFakePlugin(t, true)
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	id := "0|com.arn.scrobble|0|com.msob7y.namida|10247"

	// First post — no replace, stores the printed desktop id.
	p.sendDesktopNotification(dev.ID(), "Pano Scrobbler", id, "Song", "Artist", "")
	if r := f.argFor(0, "-r"); r != "" {
		t.Fatalf("expected no replace on first post, got -r %q", r)
	}
	key := p.notifKey(dev.ID(), id)
	if v, ok := p.notifIDs.Load(key); !ok || v != "1" {
		t.Fatalf("expected stored desktop id 1 under %q, got %v/%v", key, ok, v)
	}

	// Second post, same id — must replace the previous popup.
	p.sendDesktopNotification(dev.ID(), "Pano Scrobbler", id, "Song", "Artist", "")
	if r := f.argFor(1, "-r"); r != "1" {
		t.Fatalf("expected -r 1 on update, got %q", r)
	}
	if v, ok := p.notifIDs.Load(key); !ok || v != "2" {
		t.Fatalf("expected stored desktop id 2, got %v/%v", ok, v)
	}

	// Same id from a different device must not replace this device's popup.
	other := device.NewDevice("dev2", "Other", "phone", log.NewTest(t))
	p.sendDesktopNotification(other.ID(), "Pano Scrobbler", id, "Song", "Artist", "")
	if r := f.argFor(2, "-r"); r != "" {
		t.Fatalf("expected no replace for a different device, got -r %q", r)
	}
	if v, ok := p.notifIDs.Load(p.notifKey(other.ID(), id)); !ok || v != "3" {
		t.Fatalf("expected stored desktop id 3 under dev2 key, got %v/%v", ok, v)
	}

	// After a cancel, the entry is gone and the next post is fresh again.
	p.notifIDs.Delete(key)
	p.sendDesktopNotification(dev.ID(), "Pano Scrobbler", id, "Song", "Artist", "")
	if r := f.argFor(3, "-r"); r != "" {
		t.Fatalf("expected no replace after cancel, got -r %q", r)
	}
}

func TestNotificationPlugin_ReplaceByIDDisabled(t *testing.T) {
	p, f := newFakePlugin(t, false)
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	id := "0|com.arn.scrobble|0|com.msob7y.namida|10247"

	// Seed a stored id — with replacement disabled it must be ignored.
	p.notifIDs.Store(p.notifKey(dev.ID(), id), "7")

	p.sendDesktopNotification(dev.ID(), "Pano Scrobbler", id, "Song", "Artist", "")
	if r := f.argFor(0, "-r"); r != "" {
		t.Fatalf("expected no replace when config disabled, got -r %q", r)
	}
	// The print-id is still captured so cancel/close keeps working.
	if v, ok := p.notifIDs.Load(p.notifKey(dev.ID(), id)); !ok || v != "1" {
		t.Fatalf("expected stored desktop id 1, got %v/%v", ok, v)
	}
}

func TestNotificationPlugin_PublishesIconUpdateForWatchers(t *testing.T) {
	p := newPlugin(t)
	p.tlsConfig = &tls.Config{}
	p.iconDir = t.TempDir()
	sub := p.bus.Subscribe(4, events.TypeNotification)
	defer sub.Close()

	hash := "0123456789abcdef0123456789abcdef"
	iconPath := filepath.Join(p.iconDir, hash+".png")
	if err := os.WriteFile(iconPath, []byte("cached"), 0600); err != nil {
		t.Fatal(err)
	}
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	body := NotificationBody{
		ID: "n1", AppName: "Chat", Title: "Ada", Text: "Hello", PayloadHash: hash,
	}
	pkt, err := protocol.NewPacket("kdeconnect.notification", body)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}

	first := waitNotificationEvent(t, sub)
	if _, ok := first["iconPath"]; ok {
		t.Fatal("initial notification event should not wait for the icon")
	}
	second := waitNotificationEvent(t, sub)
	if got := second["iconPath"]; got != iconPath {
		t.Fatalf("iconPath = %v, want %q", got, iconPath)
	}
	if got := second["iconUpdate"]; got != true {
		t.Fatalf("iconUpdate = %v, want true", got)
	}
}

func waitNotificationEvent(t *testing.T, sub *events.Subscriber) map[string]any {
	t.Helper()
	select {
	case ev := <-sub.C:
		data, err := json.Marshal(ev.Payload)
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal(data, &payload); err != nil {
			t.Fatal(err)
		}
		return payload
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for notification event")
		return nil
	}
}

func TestNotificationPlugin_FetchIconReusesCacheOnRepost(t *testing.T) {
	p := newPlugin(t)
	p.tlsConfig = &tls.Config{}
	p.iconDir = t.TempDir()
	app := "Pano Scrobbler"
	id := "0|com.arn.scrobble|0|com.msob7y.namida|10247"

	// Seed the cached icon for this (app, id) — simulates the first post
	// having downloaded the phone's icon. The seed uses the same
	// sanitization as fetchIcon.
	cachedPath := filepath.Join(p.iconDir, fmt.Sprintf("%s-%s.png",
		nonAlphaNumeric.ReplaceAllString(app, "_"), sanitizeNotifID(id)))
	if err := os.WriteFile(cachedPath, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Re-post without an icon payload must reuse the cached file so the
	// popup keeps the real app icon instead of a placeholder.
	got := p.fetchIcon(context.Background(), "dev1", app, id, nil, 0, 0, false, "")
	if got != cachedPath {
		t.Fatalf("expected cached icon reuse %q, got %q", cachedPath, got)
	}

	// Unknown id, no payload, no cache → empty (theme fallback downstream).
	if got := p.fetchIcon(context.Background(), "dev1", app, "unknown-id", nil, 0, 0, false, ""); got != "" {
		t.Fatalf("expected empty icon for uncached payload-less repost, got %q", got)
	}
}

func TestFetchIconReusesRememberedPathWhenUpdateOmitsHash(t *testing.T) {
	p := newPlugin(t)
	p.tlsConfig = &tls.Config{}
	p.iconDir = t.TempDir()
	path := filepath.Join(p.iconDir, "previous-icon.png")
	if err := os.WriteFile(path, []byte("png"), 0600); err != nil {
		t.Fatal(err)
	}
	p.iconPaths[p.notifKey("dev1", "n1")] = path

	got := p.fetchIcon(context.Background(), "dev1", "App", "n1", nil, 0, 0, false, "")
	if got != path {
		t.Fatalf("payload-less update icon = %q, want remembered %q", got, path)
	}

	// The association is per device; another phone must not reuse this icon.
	if got := p.fetchIcon(context.Background(), "dev2", "App", "n1", nil, 0, 0, false, ""); got != "" {
		t.Fatalf("other device reused icon path %q", got)
	}
}

func TestNotificationCancelForgetsRememberedIcon(t *testing.T) {
	p := newPlugin(t)
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	key := p.notifKey(dev.ID(), "n1")
	p.iconPaths[key] = "/tmp/n1.png"

	body := NotificationBody{ID: "n1", IsCancel: true}
	pkt, err := protocol.NewPacket("kdeconnect.notification", body)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.iconPaths[key]; ok {
		t.Fatal("cancel must forget the notification's remembered icon path")
	}
}

func TestFetchIconUsesValidatedPayloadHash(t *testing.T) {
	p := newPlugin(t)
	p.tlsConfig = &tls.Config{}
	p.iconDir = t.TempDir()
	hash := "0123456789abcdef0123456789abcdef"
	path := filepath.Join(p.iconDir, hash+".png")
	if err := os.WriteFile(path, []byte("cached"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := p.fetchIcon(context.Background(), "dev1", "App", "id", nil, 0, 0, false, "", hash); got != path {
		t.Fatalf("hash cache path = %q, want %q", got, path)
	}
	if got := p.fetchIcon(context.Background(), "dev1", "App", "id", nil, 0, 0, false, "", "../bad"); got != "" {
		t.Fatalf("malformed hash accepted: %q", got)
	}
}

func TestSanitizeNotifID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"0|com.arn.scrobble|10247", "0_com.arn.scrobble_10247"},
		{"plain-id_1.2", "plain-id_1.2"},
		{"../../../etc/cron.d/job", ".._.._.._etc_cron.d_job"},
		{"/abs/path", "_abs_path"},
		{"a/b\\c", "a_b_c"},
		{"", "default"},
	}
	for _, tc := range cases {
		if got := sanitizeNotifID(tc.in); got != tc.want {
			t.Errorf("sanitizeNotifID(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if strings.ContainsAny(sanitizeNotifID(tc.in), `/\`) {
			t.Errorf("sanitizeNotifID(%q) keeps separators", tc.in)
		}
	}
}

func TestFetchIconRefusesTraversal(t *testing.T) {
	p := newPlugin(t)
	p.tlsConfig = &tls.Config{}
	p.iconDir = t.TempDir()

	// A traversal ID must resolve inside the icon dir. With no payload and
	// no cache it returns "" — assert nothing escapes to the parent.
	canary := filepath.Join(filepath.Dir(p.iconDir), "kcd-traversal-canary.png")
	_ = os.Remove(canary)
	traversal := "../" + filepath.Base(canary)
	if got := p.fetchIcon(context.Background(), "dev1", "App", traversal, nil, 0, 0, false, ""); got != "" {
		t.Fatalf("expected empty icon for traversal id, got %q", got)
	}
	if _, err := os.Stat(canary); !os.IsNotExist(err) {
		t.Fatalf("traversal escaped icon dir: %s exists (%v)", canary, err)
	}
}

func TestNotifySendEndsOptions(t *testing.T) {
	p, f := newFakePlugin(t, true)
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))

	// A title starting with '-' must be passed after "--" so notify-send
	// can't misparse it as a flag.
	body := NotificationBody{ID: "dash", AppName: "App", Title: "-u", Text: "-t evil"}
	pkt, _ := protocol.NewPacket("kdeconnect.notification", body)
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // sendDesktopNotification runs async
	var call []string
	waitFor(t, "notify-send invocation", func() bool {
		call = f.lastCall()
		return call != nil
	})
	sep := -1
	for i, a := range call {
		if a == "--" {
			sep = i
		}
	}
	if sep < 0 {
		t.Fatalf("expected -- separator in notify-send args: %q", call)
	}
	for _, want := range []string{"-u", "-t evil"} {
		found := false
		for _, a := range call[sep+1:] {
			if a == want {
				found = true
			}
		}
		if !found {
			t.Errorf("expected %q after -- in %q", want, call)
		}
	}
}

func TestNotificationPlugin_ShowIconsGating(t *testing.T) {
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))

	// Default (show_icons = false): an explicit empty icon — popups render
	// icon-less and daemons won't derive a placeholder from the app name.
	p, f := newFakePlugin(t, true)
	p.sendDesktopNotification(dev.ID(), "Pano Scrobbler", "id-1", "Song", "Artist", "")
	if got := f.argFor(0, "-i"); got != "" {
		t.Fatalf("expected empty -i by default, got -i %q", got)
	}

	// show_icons = true: -i carries the icon path/name.
	p2, f2 := newFakePlugin(t, true)
	p2.cfg.ShowIcons = true
	p2.sendDesktopNotification(dev.ID(), "Pano Scrobbler", "id-2", "Song", "Artist", "/tmp/icon.png")
	if got := f2.argFor(0, "-i"); got != "/tmp/icon.png" {
		t.Fatalf("expected -i /tmp/icon.png with icons enabled, got %q", got)
	}
}

// gdbusCalls returns the recorded CloseNotification invocations.
func (f *fakeNotifier) gdbusCalls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		if len(c) > 0 && c[0] == "gdbus" {
			out = append(out, c)
		}
	}
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func postAndCancel(t *testing.T, p *NotificationPlugin, dev device.Peer, id string) {
	t.Helper()
	p.sendDesktopNotification(dev.ID(), "Pano Scrobbler", id, "Song", "Artist", "")
	body := NotificationBody{ID: id, IsCancel: true}
	pkt, _ := protocol.NewPacket("kdeconnect.notification", body)
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle(cancel) returned error: %v", err)
	}
}

func TestNotificationPlugin_CancelGrace_RePostWithinWindow(t *testing.T) {
	p, f := newFakePlugin(t, true)
	p.cfg.CancelGraceMS = 200
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	id := "0|com.arn.scrobble|0|com.msob7y.namida|10247"
	key := p.notifKey(dev.ID(), id)

	// Post then cancel — the close is deferred, the popup stays open.
	postAndCancel(t, p, dev, id)
	if len(f.gdbusCalls()) != 0 {
		t.Fatalf("expected no immediate close under cancel-grace, got %d gdbus calls", len(f.gdbusCalls()))
	}
	if v, ok := p.notifIDs.Load(key); !ok || v != "1" {
		t.Fatalf("expected desktop id 1 retained during grace, got %v/%v", ok, v)
	}

	// Re-post within the window — must update in place, not close+reopen.
	p.sendDesktopNotification(dev.ID(), "Pano Scrobbler", id, "Song", "Artist", "")
	if r := f.argFor(1, "-r"); r != "1" {
		t.Fatalf("expected -r 1 on re-post during grace, got %q", r)
	}

	// Wait past the grace window: the deferred close must have been cancelled.
	time.Sleep(250 * time.Millisecond)
	if len(f.gdbusCalls()) != 0 {
		t.Fatalf("expected deferred close cancelled on re-post, got %d gdbus calls", len(f.gdbusCalls()))
	}
	if v, ok := p.notifIDs.Load(key); !ok || v != "2" {
		t.Fatalf("expected desktop id 2 after in-place update, got %v/%v", ok, v)
	}
}

func TestNotificationPlugin_CancelGrace_NoRePost(t *testing.T) {
	p, f := newFakePlugin(t, true)
	p.cfg.CancelGraceMS = 50
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	id := "0|com.arn.scrobble|0|com.msob7y.namida|10247"
	key := p.notifKey(dev.ID(), id)

	postAndCancel(t, p, dev, id)
	if len(f.gdbusCalls()) != 0 {
		t.Fatalf("expected no immediate close under cancel-grace, got %d gdbus calls", len(f.gdbusCalls()))
	}

	// No re-post: after the grace window the popup is closed and the entry dropped.
	waitFor(t, "deferred close", func() bool {
		if len(f.gdbusCalls()) != 1 {
			return false
		}
		_, ok := p.notifIDs.Load(key)
		return !ok
	})
	if got := f.gdbusCalls()[0][len(f.gdbusCalls()[0])-1]; got != "1" {
		t.Fatalf("expected gdbus close of desktop id 1, got %q", got)
	}
}

func TestNotificationPlugin_CancelGraceDisabled(t *testing.T) {
	p, f := newFakePlugin(t, true)
	p.cfg.CancelGraceMS = 0
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	id := "0|com.arn.scrobble|0|com.msob7y.namida|10247"
	key := p.notifKey(dev.ID(), id)

	postAndCancel(t, p, dev, id)
	waitFor(t, "immediate gdbus close", func() bool {
		if _, ok := p.notifIDs.Load(key); ok {
			return false
		}
		return len(f.gdbusCalls()) == 1
	})
	if got := f.gdbusCalls()[0][len(f.gdbusCalls()[0])-1]; got != "1" {
		t.Fatalf("expected gdbus close of desktop id 1, got %q", got)
	}
}

// captureSender implements device.Sender and records outbound packets.
type captureSender struct {
	id   string
	sent []*protocol.Packet
}

func (s *captureSender) ID() string                    { return s.id }
func (s *captureSender) Name() string                  { return "test" }
func (s *captureSender) State() device.PairingState    { return device.StatePaired }
func (s *captureSender) Send(p *protocol.Packet) error { s.sent = append(s.sent, p); return nil }
func (s *captureSender) IsConnected() bool             { return true }
func (s *captureSender) RemoteIP() net.IP              { return nil }
func (s *captureSender) PeerCert() *x509.Certificate   { return nil }
func (s *captureSender) HasCapability(string) bool     { return true }

func TestNotificationPlugin_Dismiss(t *testing.T) {
	p := newPlugin(t)
	dev := &captureSender{id: "dev1"}

	if err := p.Dismiss(dev, "notif-123"); err != nil {
		t.Fatalf("Dismiss returned error: %v", err)
	}
	if len(dev.sent) != 1 {
		t.Fatalf("sent %d packets, want 1", len(dev.sent))
	}
	pkt := dev.sent[0]
	if pkt.Type != "kdeconnect.notification.request" {
		t.Errorf("packet type = %q, want kdeconnect.notification.request", pkt.Type)
	}
	var body struct {
		Cancel string `json:"cancel"`
	}
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		t.Fatalf("unmarshal dismiss body: %v", err)
	}
	if body.Cancel != "notif-123" {
		t.Errorf("cancel = %q, want %q", body.Cancel, "notif-123")
	}
}

func TestNotificationPlugin_EventCarriesID(t *testing.T) {
	// notify_dismiss and notification.canceled are keyed by this id.
	p := newPlugin(t)
	sub := p.bus.Subscribe(1, events.TypeNotification)
	defer sub.Close()
	dev := device.NewDevice("dev1", "Test", "phone", log.NewTest(t))
	pkt, _ := protocol.NewPacket("kdeconnect.notification", NotificationBody{ID: "n-42", AppName: "App", Title: "Hi", Text: "there", IsClearable: true})
	if err := p.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	select {
	case evt := <-sub.C:
		if got := evt.Payload.(map[string]any)["id"]; got != "n-42" {
			t.Fatalf("id = %v, want n-42", got)
		}
	case <-time.After(time.Second):
		t.Fatal("no notification event")
	}
}

func TestTruncateUTF8DoesNotSplitRune(t *testing.T) {
	s := "ab😀cd"
	if got := truncateUTF8(s, 3); got != "ab" {
		t.Fatalf("truncateUTF8(%q, 3) = %q, want %q", s, got, "ab")
	}
	if got := truncateUTF8(s, 6); got != "ab😀" {
		t.Fatalf("truncateUTF8(%q, 6) = %q, want %q", s, got, "ab😀")
	}
	if got := truncateUTF8(s, 0); got != "" {
		t.Fatalf("truncateUTF8(%q, 0) = %q, want empty", s, got)
	}
}

func TestTruncateUTF8KeepsRuneBoundary(t *testing.T) {
	cases := []struct {
		in    string
		limit int
		want  string
	}{
		{"hello", 5, "hello"},
		{"hello", 4, "hell"},
		{"a🙂b", 4, "a"},
		{"a🙂b", 5, "a🙂"},
		{"🙂🙂", 5, "🙂"},
	}
	for _, tc := range cases {
		if got := truncateUTF8(tc.in, tc.limit); got != tc.want {
			t.Errorf("truncateUTF8(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
		}
	}
}
