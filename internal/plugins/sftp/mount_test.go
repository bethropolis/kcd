package sftp

import (
	"context"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func newTestPlugin(t *testing.T, mountDir string) *SftpPlugin {
	t.Helper()
	cfg := config.SFTPConfig{}
	cfg.MountDir = mountDir
	p := NewSftpPlugin(cfg, nil, log.NewTest(t))
	p.hostKeys = newHostKeyStore(filepath.Join(t.TempDir(), hostKeyStoreFilename))
	p.sshAuthenticate = func(_ context.Context, deviceID string, _ SftpBody) error {
		commit, _, err := p.hostKeys.authorize(deviceID, testHostKey(t))
		if err != nil {
			return err
		}
		return commit()
	}
	return p
}

func TestSFTPBackendForOS(t *testing.T) {
	tests := []struct {
		configured string
		goos       string
		want       string
		wantErr    bool
	}{
		{"auto", "darwin", "native", false},
		{"", "darwin", "native", false},
		{"auto", "linux", "sshfs", false},
		{"sshfs", "darwin", "sshfs", false},
		{"sshfs", "linux", "sshfs", false},
		{"native", "linux", "", true},
		{"invalid", "darwin", "", true},
	}
	for _, tc := range tests {
		got, err := sftpBackendForOS(tc.configured, tc.goos)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("sftpBackendForOS(%q, %q) = %q, %v; want %q, error=%v", tc.configured, tc.goos, got, err, tc.want, tc.wantErr)
		}
	}
}

// Mounting an already-mounted device must not reach sshfs. Verified without a
// real sshfs by pointing an existing mount entry at the path: a second mount
// returns that path instead of trying to exec over it.
func TestMountWithBody_IsIdempotent(t *testing.T) {
	dir := t.TempDir()
	p := newTestPlugin(t, dir)

	existing := filepath.Join(dir, "kcd-sftp-dev1")
	if err := os.MkdirAll(existing, 0700); err != nil {
		t.Fatal(err)
	}
	useFakeMountTable(t, "phone:/storage/emulated/0 "+existing+" fuse.sshfs rw 0 0\n")
	p.mountPoints["dev1"] = existing

	body := SftpBody{IP: "192.168.1.42", Port: "1776", User: "u0_a123", Password: "x", Path: "/storage/emulated/0"}

	got, err := p.mountWithSSHFS(context.Background(), "dev1", body, "", false)
	if err != nil {
		t.Fatalf("second mount should succeed by reusing the mount point, got: %v", err)
	}
	if got != existing {
		t.Errorf("second mount returned %q, want the existing mount point %q", got, existing)
	}
}

func TestUnmount_NotMountedIsDistinguishable(t *testing.T) {
	bus := events.NewBus(log.NewTest(t))
	sub := bus.Subscribe(0, events.TypeSftpUnmounted)
	defer sub.Close()

	p := newTestPlugin(t, t.TempDir())
	p.bus = bus

	err := p.Unmount("never-mounted")
	if err == nil {
		t.Fatal("expected an error for an unmounted device")
	}
	if !strings.Contains(err.Error(), "not mounted") {
		t.Errorf("error should say 'not mounted' so clients can react to it, got: %v", err)
	}
	select {
	case ev := <-sub.C:
		if ev.Type != events.TypeSftpUnmounted {
			t.Errorf("got event %s, want %s", ev.Type, events.TypeSftpUnmounted)
		}
	case <-time.After(time.Second):
		t.Fatal("an idempotent unmount must publish sftp.unmounted to clear stale clients")
	}
}

// A caller must stop waiting when a release is wedged, but the shared call
// stays registered so another caller cannot start a second umount.
func TestUnmountContextTimesOutWhileReleaseIsInFlight(t *testing.T) {
	p := newTestPlugin(t, t.TempDir())
	call := &unmountCall{done: make(chan struct{})}
	p.unmounts["dev1"] = call

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	err := p.UnmountContext(ctx, "dev1")
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("expected a release-in-progress timeout, got %v", err)
	}
	if p.unmounts["dev1"] != call {
		t.Fatal("timed-out caller discarded the shared release")
	}

	close(call.done)
	if err := p.UnmountContext(context.Background(), "dev1"); err != nil {
		t.Fatalf("completed release should return its result, got %v", err)
	}
}

func TestWaitForUnmountHonorsContext(t *testing.T) {
	p := newTestPlugin(t, t.TempDir())
	call := &unmountCall{done: make(chan struct{})}
	p.unmounts["dev1"] = call

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	err := p.waitForUnmount(ctx, "dev1")
	if err == nil || !strings.Contains(err.Error(), "still in progress") {
		t.Fatalf("expected a previous-release error, got %v", err)
	}

	close(call.done)
	if err := p.waitForUnmount(context.Background(), "dev1"); err != nil {
		t.Fatalf("release completion should unblock a mount, got %v", err)
	}
}

type sftpTestPeer struct{ id string }

func (s sftpTestPeer) ID() string                    { return s.id }
func (s sftpTestPeer) Name() string                  { return "Phone" }
func (s sftpTestPeer) State() device.PairingState    { return device.StatePaired }
func (s sftpTestPeer) Send(_ *protocol.Packet) error { return nil }
func (s sftpTestPeer) IsConnected() bool             { return true }
func (s sftpTestPeer) RemoteIP() net.IP              { return net.IPv4(127, 0, 0, 1) }
func (s sftpTestPeer) PeerCert() *x509.Certificate   { return nil }
func (s sftpTestPeer) HasCapability(string) bool     { return true }

func TestOnDisconnectEvictsCredentialsImmediately(t *testing.T) {
	p := newTestPlugin(t, t.TempDir())
	p.lastBody["dev1"] = SftpBody{Password: "secret"}

	p.OnDisconnect(sftpTestPeer{id: "dev1"})

	if _, ok := p.lastBody["dev1"]; ok {
		t.Fatal("disconnect must evict cached credentials synchronously")
	}
}

func TestIsKcdNativeMountPathScopesByDevice(t *testing.T) {
	deviceID := "phone-0123456789abcdef"
	path := filepath.Join("/Volumes", nativeVolumeHost("Phone", deviceID))
	if !isKcdNativeMountPath(path, deviceID) {
		t.Fatalf("native path %q not identified for its device", path)
	}
	if isKcdNativeMountPath(path, "other-0123456789abcdef") {
		t.Fatal("native path matched a different device")
	}
	if isKcdNativeMountPath(filepath.Join("/Volumes", "unrelated"), deviceID) {
		t.Fatal("unrelated volume matched a kcd device")
	}
}

func TestSshfsHint(t *testing.T) {
	tests := []struct {
		name    string
		msg     string
		wantSub string // "" means no hint expected
	}{
		{
			name:    "fuse permission denied",
			msg:     "fusermount3: failed to access mountpoint /mnt/x: Permission denied",
			wantSub: "/etc/fuse.conf",
		},
		{
			name:    "operation not permitted",
			msg:     "fusermount: mount failed: Operation not permitted",
			wantSub: "/etc/fuse.conf",
		},
		{
			name:    "sshfs binary missing",
			msg:     `exec: "sshfs": executable file not found in $PATH`,
			wantSub: "sshfs is not installed",
		},
		{
			// Textually indistinguishable from the fuse.conf case above, and
			// genuinely ambiguous on its own. mountWithBody is now idempotent,
			// so this message is no longer produced by a duplicate mount --
			// the ambiguity is resolved upstream rather than by the hint.
			name:    "permission denied on mountpoint",
			msg:     "fusermount3: failed to access mountpoint /mnt/kcd-sftp-dev1: Permission denied",
			wantSub: "/etc/fuse.conf",
		},
		{
			// Names fusermount3 but is not a fuse.conf problem.
			name:    "unrelated fusermount error",
			msg:     "fusermount3: entry for /mnt/kcd-sftp-dev1 is not a directory",
			wantSub: "",
		},
		{
			name:    "unknown failure",
			msg:     "read: Connection reset by peer",
			wantSub: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sshfsHintForOS("linux", tc.msg)
			if tc.wantSub == "" {
				if got != "" {
					t.Errorf("expected no hint, got:\n%s", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantSub) {
				t.Errorf("hint missing %q, got:\n%s", tc.wantSub, got)
			}
		})
	}
}

// Mount state transitions must reach the bus, since that is the only way a
// client can render a mount toggle without inspecting the host mount table.
func TestMountStateEventsPublished(t *testing.T) {
	bus := events.NewBus(log.NewTest(t))
	sub := bus.Subscribe(0, events.TypeSftpMounted, events.TypeSftpUnmounted)
	defer sub.Close()

	p := newTestPlugin(t, t.TempDir())
	p.bus = bus

	// The idempotent path reuses the mount point without a state change, so it
	// must not announce a transition that did not happen.
	mountPoint := "/mnt/kcd-sftp-dev1"
	useFakeMountTable(t, "phone:/storage/emulated/0 "+mountPoint+" fuse.sshfs rw 0 0\n")
	p.mountPoints["dev1"] = mountPoint
	if _, err := p.mountWithSSHFS(context.Background(), "dev1", SftpBody{}, "", false); err != nil {
		t.Fatalf("idempotent mount: %v", err)
	}
	select {
	case ev := <-sub.C:
		t.Fatalf("unexpected event on a no-op mount: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}

	p.publishMounted("dev1", "/mnt/kcd-sftp-dev1", "/storage/ABCD-1234")
	ev := <-sub.C
	if ev.Type != events.TypeSftpMounted {
		t.Fatalf("got %s, want %s", ev.Type, events.TypeSftpMounted)
	}
	if got := ev.Payload.(map[string]any)["mountPoint"]; got != "/mnt/kcd-sftp-dev1" {
		t.Errorf("mountPoint = %v, want /mnt/kcd-sftp-dev1", got)
	}
	if got := ev.Payload.(map[string]any)["volume"]; got != "/storage/ABCD-1234" {
		t.Errorf("volume = %v, want /storage/ABCD-1234", got)
	}

	p.publishUnmounted("dev1", "/mnt/kcd-sftp-dev1")
	ev = <-sub.C
	if ev.Type != events.TypeSftpUnmounted {
		t.Fatalf("got %s, want %s", ev.Type, events.TypeSftpUnmounted)
	}
}

func TestInfoReportsMountState(t *testing.T) {
	mountPoint := "/mnt/kcd-sftp-dev1"
	useFakeMountTable(t, "phone:/storage/emulated/0 "+mountPoint+" fuse.sshfs rw 0 0\n")
	p := newTestPlugin(t, t.TempDir())
	p.lastBody["dev1"] = SftpBody{IP: "192.168.1.42", User: "u0_a123", Path: "/storage/emulated/0"}

	if info := p.Info("dev1", false); info.Mounted {
		t.Error("reported mounted with no mount tracked")
	}

	p.mountPoints["dev1"] = mountPoint
	info := p.Info("dev1", false)
	if !info.Mounted {
		t.Error("reported not mounted while a mount is tracked")
	}
	if info.MountPoint != mountPoint {
		t.Errorf("MountPoint = %q, want %s", info.MountPoint, mountPoint)
	}
}

// The reported bug: the daemon still had a device cached as mounted, but the
// kernel had no such mount, so fusermount failed with "not found in
// /etc/mtab" forever. Keeping the cached state on failure -- correct for a
// mount that really is still there -- meant this state could never clear,
// leaving the device unable to mount or unmount again.
func TestUnmount_ClearsStateWhenKernelHasNoMount(t *testing.T) {
	dir := t.TempDir()
	useFakeMountTable(t, "proc /proc proc rw 0 0\n")

	p := newTestPlugin(t, dir)
	mountPoint := filepath.Join(dir, "kcd-sftp-dev1")
	if err := os.MkdirAll(mountPoint, 0700); err != nil {
		t.Fatal(err)
	}
	p.mountPoints["dev1"] = mountPoint

	if err := p.Unmount("dev1"); err != nil {
		t.Fatalf("unmounting a mount the kernel already dropped must succeed, got: %v", err)
	}
	if _, cached := p.mountPoints["dev1"]; cached {
		t.Error("cached state survived; the device stays wedged as mounted")
	}
	if _, err := os.Stat(mountPoint); !os.IsNotExist(err) {
		t.Error("leftover mount directory was not removed")
	}
	if p.MountedPath("dev1") != "" {
		t.Error("MountedPath still reports the device as mounted")
	}
}

// With an empty cache and nothing in the kernel, a leftover directory from an
// earlier release should still be cleaned up.
func TestUnmount_RemovesLeftoverDirectoryWithoutCache(t *testing.T) {
	dir := t.TempDir()
	useFakeMountTable(t, "proc /proc proc rw 0 0\n")

	p := newTestPlugin(t, dir)
	leftover := filepath.Join(dir, "kcd-sftp-dev1")
	if err := os.MkdirAll(leftover, 0700); err != nil {
		t.Fatal(err)
	}

	err := p.Unmount("dev1")
	if err == nil || !strings.Contains(err.Error(), "not mounted") {
		t.Errorf("want a 'not mounted' error, got: %v", err)
	}
	if _, statErr := os.Stat(leftover); !os.IsNotExist(statErr) {
		t.Error("leftover directory survived; it will block the next mount's MkdirAll forever")
	}
}

// A genuinely live mount must still be released through fusermount, and the
// normal path must not be short-circuited by the new kernel check.
func TestUnmount_LiveMountTakesTheReleasePath(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("a fixture mount cannot safely exercise macOS umount and diskutil")
	}
	dir := t.TempDir()
	mountPoint := filepath.Join(dir, "kcd-sftp-dev1")
	if err := os.MkdirAll(mountPoint, 0700); err != nil {
		t.Fatal(err)
	}

	// Present in the kernel's view, so the release path runs. Nothing is
	// actually mounted here, so fusermount will fail -- the point is that we
	// got as far as trying it and then kept the state, because the mount is
	// (as far as we can tell) still there.
	useFakeMountTable(t, "phone:/storage/emulated/0 "+mountPoint+" fuse.sshfs rw 0 0\n")

	p := newTestPlugin(t, dir)
	p.mountPoints["dev1"] = mountPoint

	err := p.Unmount("dev1")
	if err != nil && !strings.Contains(err.Error(), "could not be released") {
		t.Errorf("unexpected error shape: %v", err)
	}
	if _, cached := p.mountPoints["dev1"]; !cached {
		t.Error("state was dropped for a mount the kernel still reports; it should stay retryable")
	}
}

// Shutdown has to release mounts: OnDisconnect never fires on a graceful stop,
// so without this every restart leaves the phone's storage mounted.
//
// What UnmountAll owns is visiting every tracked device, concurrently, and
// publishing the transition. Releasing a genuinely live mount needs a real
// FUSE mount, which a unit test cannot create -- so the table here reports the
// mounts as already gone, and each Unmount clears its own state on that path.
// The live-release path is covered by TestUnmount_LiveMountTakesTheReleasePath.
func TestUnmountAll_VisitsEveryTrackedDevice(t *testing.T) {
	useFakeMountTable(t, "proc /proc proc rw 0 0\n")

	bus := events.NewBus(log.NewTest(t))
	sub := bus.Subscribe(0, events.TypeSftpUnmounted)
	defer sub.Close()

	p := newTestPlugin(t, t.TempDir())
	p.bus = bus
	for _, id := range []string{"dev1", "dev2", "dev3"} {
		p.mountPoints[id] = p.mountPointFor(id)
	}

	p.UnmountAll(context.Background())

	if left := p.mountPoints; len(left) != 0 {
		t.Errorf("still tracking %d mount(s) after UnmountAll: %v", len(left), left)
	}
	for i := range 3 {
		select {
		case <-sub.C:
		case <-time.After(time.Second):
			t.Fatalf("only %d of 3 sftp.unmounted events arrived", i)
		}
	}
}

func TestUnmountAll_NoMountsIsANoOp(t *testing.T) {
	p := newTestPlugin(t, t.TempDir())
	p.UnmountAll(context.Background()) // must not block or panic
}

// The budget is what protects shutdown from a wedged FUSE mount, so an expired
// context has to end the wait rather than hang it.
func TestUnmountAll_RespectsContextBudget(t *testing.T) {
	p := newTestPlugin(t, t.TempDir())
	p.mountPoints["dev1"] = p.mountPointFor("dev1")
	// The kernel does not know this mount, so Unmount takes the
	// already-released path and returns; the point is that a cancelled context
	// still terminates the call.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		p.UnmountAll(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("UnmountAll ignored a cancelled context")
	}

	// UnmountAll returns as soon as ctx is done, so the unmount it spawned is
	// still in flight. Wait for it before the test ends: it logs as it goes,
	// and t.Log after the test completes is what the race detector catches.
	deadline := time.Now().Add(5 * time.Second)
	for {
		p.mu.RLock()
		_, tracked := p.mountPoints["dev1"]
		p.mu.RUnlock()
		if !tracked {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the in-flight unmount never finished after UnmountAll returned")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A cached mount dropped by the kernel must be evicted by MountedPath,
// clearing memory, publishing sftp.unmounted, and deleting the leftover directory.
func TestMountedPath_ClearsStaleCacheWhenKernelHasNoMount(t *testing.T) {
	dir := t.TempDir()
	useFakeMountTable(t, "proc /proc proc rw 0 0\n")

	bus := events.NewBus(log.NewTest(t))
	sub := bus.Subscribe(0, events.TypeSftpUnmounted)
	defer sub.Close()

	p := newTestPlugin(t, dir)
	p.bus = bus
	mountPoint := filepath.Join(dir, "kcd-sftp-dev1")
	if err := os.MkdirAll(mountPoint, 0700); err != nil {
		t.Fatal(err)
	}
	p.mountPoints["dev1"] = mountPoint

	if got := p.MountedPath("dev1"); got != "" {
		t.Fatalf("MountedPath should return empty for dropped mount, got %q", got)
	}

	if _, cached := p.mountPoints["dev1"]; cached {
		t.Error("stale cache entry was not evicted")
	}

	if _, err := os.Stat(mountPoint); !os.IsNotExist(err) {
		t.Error("leftover mount directory was not removed")
	}

	select {
	case ev := <-sub.C:
		if ev.Type != events.TypeSftpUnmounted {
			t.Errorf("got event %s, want %s", ev.Type, events.TypeSftpUnmounted)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for sftp.unmounted event")
	}
}

// When a cached mount has dropped from the kernel, mountWithBody must not
// short-circuit with "reusing mount point"; it must clear the dead entry and
// attempt a fresh mount.
func TestMountWithBody_DoesNotReuseStaleMount(t *testing.T) {
	dir := t.TempDir()
	useFakeMountTable(t, "proc /proc proc rw 0 0\n")

	p := newTestPlugin(t, dir)
	mountPoint := filepath.Join(dir, "kcd-sftp-dev1")
	if err := os.MkdirAll(mountPoint, 0700); err != nil {
		t.Fatal(err)
	}
	p.mountPoints["dev1"] = mountPoint

	called := false
	p.runSSHFS = func(ctx context.Context, args []string, password, mp, devID string) error {
		called = true
		if mp != mountPoint {
			t.Errorf("mountPoint = %q, want %q", mp, mountPoint)
		}
		useFakeMountTable(t, "phone:/storage/emulated/0 "+mp+" fuse.sshfs rw 0 0\n")
		return nil
	}

	body := SftpBody{IP: "192.168.1.42", Port: "1776", User: "u0_a123", Password: "x", Path: "/storage/emulated/0"}
	got, err := p.mountWithSSHFS(context.Background(), "dev1", body, "", false)
	if err != nil {
		t.Fatalf("mountWithBody failed: %v", err)
	}
	if !called {
		t.Error("mountWithBody incorrectly reused stale mount point without invoking runner")
	}
	if got != mountPoint {
		t.Errorf("got %q, want %q", got, mountPoint)
	}
}

// A failing sshfs run must clean up the mount directory and not retain the cache.
func TestMountWithBody_RunSSHFSFailureCleansUpAndReturnsError(t *testing.T) {
	dir := t.TempDir()
	useFakeMountTable(t, "proc /proc proc rw 0 0\n")

	p := newTestPlugin(t, dir)
	p.runSSHFS = func(ctx context.Context, args []string, password, mp, devID string) error {
		return fmt.Errorf("sshfs failed: connection refused\nread: Connection reset by peer")
	}

	body := SftpBody{IP: "192.168.1.42", Port: "1776", User: "u0_a123", Password: "x", Path: "/storage/emulated/0"}
	_, err := p.mountWithSSHFS(context.Background(), "dev1", body, "", false)
	if err == nil {
		t.Fatal("expected mountWithBody to fail")
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("unexpected error: %v", err)
	}

	mountPoint := p.mountPointFor("dev1")
	if _, err := os.Stat(mountPoint); !os.IsNotExist(err) {
		t.Error("mount point directory was not cleaned up on failure")
	}
	if _, cached := p.mountPoints["dev1"]; cached {
		t.Error("failed mount was retained in cache")
	}
}

// Running defaultRunSSHFS with a missing binary returns a clear error with install hint.
func TestDefaultRunSSHFS_MissingBinaryReturnsHint(t *testing.T) {
	// Hermetic: resolve sshfs from an empty dir so a host install cannot
	// turn the missing-binary case into a real mount attempt.
	t.Setenv("PATH", t.TempDir())

	p := newTestPlugin(t, t.TempDir())
	mountPoint := filepath.Join(t.TempDir(), "kcd-sftp-dev1")

	err := p.defaultRunSSHFS(context.Background(), []string{"arg"}, "secret", mountPoint, "dev1")
	if err == nil {
		t.Fatal("expected error from defaultRunSSHFS")
	}
	if !strings.Contains(err.Error(), "sshfs failed:") {
		t.Errorf("expected 'sshfs failed:' in error, got: %v", err)
	}
	wantHint := "Hint: sshfs is not installed"
	if runtime.GOOS == "darwin" {
		wantHint = "macFUSE-compatible SSHFS"
	}
	if !strings.Contains(err.Error(), wantHint) {
		t.Errorf("expected install hint %q in error, got: %v", wantHint, err)
	}
}

// The mount context is canceled by callers as soon as the mount appears
// (mountWithBodyNamed defers cancel). That cancel must not kill sshfs: the
// FUSE daemon outlives the mount request. Regression test for mounts that
// appeared in the kernel but whose reads failed with ECONNREFUSED because
// the daemon was SIGKILLed right after a successful mount.
func TestDefaultRunSSHFS_CancelAfterMountDoesNotKillSSHFS(t *testing.T) {
	mountsPath := useFakeMountTable(t, "proc /proc proc rw 0 0\n")

	binDir := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "stub.pid")
	stub := "#!/bin/sh\n" +
		"printf 'phone:/storage/emulated/0 %s fuse.sshfs rw 0 0\\n' \"$2\" >> \"$KCD_FAKE_MOUNTS\"\n" +
		"echo $$ > \"$KCD_STUB_PIDFILE\"\n" +
		"exec sleep 30\n"
	if err := os.WriteFile(filepath.Join(binDir, "sshfs"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KCD_FAKE_MOUNTS", mountsPath)
	t.Setenv("KCD_STUB_PIDFILE", pidFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(context.Background())
	p := newTestPlugin(t, t.TempDir())
	mountPoint := filepath.Join(t.TempDir(), "kcd-sftp-dev1")

	if err := p.defaultRunSSHFS(ctx, []string{"remote", mountPoint}, "secret", mountPoint, "dev1"); err != nil {
		t.Fatalf("defaultRunSSHFS: %v", err)
	}

	// Wait for the stub to record its pid, then take ownership of cleanup.
	var pid int
	deadline := time.Now().Add(2 * time.Second)
	for {
		b, err := os.ReadFile(pidFile)
		if err == nil {
			if pid, err = strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("stub sshfs never recorded its pid (last err: %v)", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatalf("find stub process %d: %v", pid, err)
	}
	t.Cleanup(func() { _ = proc.Kill() })

	// Simulate the caller canceling the mount context on return, then
	// bounded-wait: the stub must survive the whole window. A buggy
	// CommandContext cancel kills it almost immediately.
	cancel()
	aliveUntil := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(aliveUntil) {
		if err := proc.Signal(syscall.Signal(0)); err != nil {
			t.Fatalf("sshfs stub (pid %d) was killed by context cancel after successful mount: %v", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
