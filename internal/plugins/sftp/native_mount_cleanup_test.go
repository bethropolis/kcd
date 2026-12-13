package sftp

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func kcdNativeMount(deviceID string) string {
	return kcdNativeMountNamed("Phone", deviceID)
}

func kcdNativeMountNamed(name, deviceID string) string {
	return filepath.Join("/Volumes", nativeVolumeHost(name, deviceID))
}

func TestIsKcdNativeMountScopesToKcdNamesAndLocation(t *testing.T) {
	kcdPath := kcdNativeMount("device-1")
	tests := []struct {
		name  string
		mount mountEntry
		want  bool
	}{
		{name: "kcd webdav", mount: mountEntry{mountPoint: kcdPath, fsType: "webdav"}, want: true},
		{name: "kcd webdav with trailing slash", mount: mountEntry{mountPoint: kcdPath + "/", fsType: "webdav"}, want: true},
		{name: "wrong filesystem", mount: mountEntry{mountPoint: kcdPath, fsType: "fuse.sshfs"}, want: false},
		{name: "outside volumes", mount: mountEntry{mountPoint: "/tmp/" + filepath.Base(kcdPath), fsType: "webdav"}, want: false},
		{name: "nested under volumes", mount: mountEntry{mountPoint: kcdPath + "/nested", fsType: "webdav"}, want: false},
		{name: "missing kcd marker", mount: mountEntry{mountPoint: "/Volumes/phone.localhost", fsType: "webdav"}, want: false},
		{name: "short hash", mount: mountEntry{mountPoint: "/Volumes/phone-kcd-abc.localhost", fsType: "webdav"}, want: false},
		{name: "non hex hash", mount: mountEntry{mountPoint: "/Volumes/phone-kcd-zzzzzzzzzzzzzzzz.localhost", fsType: "webdav"}, want: false},
		{name: "unrelated webdav", mount: mountEntry{mountPoint: "/Volumes/Work", fsType: "webdav"}, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isKcdNativeMount(tc.mount); got != tc.want {
				t.Fatalf("isKcdNativeMount(%+v) = %v, want %v", tc.mount, got, tc.want)
			}
		})
	}
}

func TestKcdNativeMountsForDeviceMatchesOldAndNewNames(t *testing.T) {
	deviceID := "device-1"
	oldName := kcdNativeMountNamed("Old Phone", deviceID)
	newName := kcdNativeMountNamed("New Phone", deviceID)
	otherDevice := kcdNativeMount("device-2")
	unrelated := "/Volumes/Work"

	mounts := []mountEntry{
		{mountPoint: oldName, fsType: "webdav"},
		{mountPoint: unrelated, fsType: "webdav"},
		{mountPoint: newName, fsType: "webdav"},
		{mountPoint: otherDevice, fsType: "webdav"},
		{mountPoint: kcdNativeMountNamed("Old Phone", deviceID), fsType: "fuse.sshfs"},
	}

	got := kcdNativeMountsForDevice(mounts, deviceID)
	if len(got) != 2 || got[0] != oldName || got[1] != newName {
		t.Fatalf("kcdNativeMountsForDevice = %v, want [%s %s]", got, oldName, newName)
	}
}

func TestCleanupKcdNativeMountsForDeviceReleasesAllMatchesOnly(t *testing.T) {
	deviceID := "device-1"
	oldName := kcdNativeMountNamed("Old Phone", deviceID)
	newName := kcdNativeMountNamed("New Phone", deviceID)
	otherDevice := kcdNativeMount("device-2")
	unrelated := "/Volumes/Work"
	mounted := map[string]bool{
		oldName: true, newName: true, otherDevice: true, unrelated: true,
	}
	var unmounted []string
	unmount := func(path string, force bool) ([]byte, error) {
		if force {
			t.Fatalf("unexpected forced unmount of %s", path)
		}
		unmounted = append(unmounted, path)
		mounted[path] = false
		return nil, nil
	}

	result := cleanupKcdNativeMountsForDevice(
		[]mountEntry{
			{mountPoint: oldName, fsType: "webdav"},
			{mountPoint: newName, fsType: "webdav"},
			{mountPoint: otherDevice, fsType: "webdav"},
			{mountPoint: unrelated, fsType: "webdav"},
		},
		deviceID,
		unmount,
		func(path string) bool { return mounted[path] },
	)
	if len(result.Failed) != 0 {
		t.Fatalf("unexpected failures: %+v", result.Failed)
	}
	if len(result.Released) != 2 || result.Released[0] != oldName || result.Released[1] != newName {
		t.Fatalf("released = %v, want [%s %s]", result.Released, oldName, newName)
	}
	if len(unmounted) != 2 {
		t.Fatalf("unmounted %v, want only the device's mounts", unmounted)
	}
	if !mounted[otherDevice] || !mounted[unrelated] {
		t.Fatal("cleanup released an unrelated WebDAV mount")
	}
}

func TestCleanupKcdNativeMountsReleasesAfterNormalUnmount(t *testing.T) {
	path := kcdNativeMount("device-1")
	mounted := map[string]bool{path: true}
	calls := 0
	unmount := func(got string, force bool) ([]byte, error) {
		calls++
		if got != path {
			t.Fatalf("unmount path = %q, want %q", got, path)
		}
		if force {
			t.Fatal("normal unmount success should not force")
		}
		mounted[path] = false
		return nil, nil
	}

	result := cleanupKcdNativeMounts(
		[]mountEntry{{mountPoint: path, fsType: "webdav"}},
		unmount,
		func(got string) bool { return mounted[got] },
		true, nativeInstanceToken(),
	)
	if len(result.Failed) != 0 {
		t.Fatalf("unexpected failures: %+v", result.Failed)
	}
	if len(result.Released) != 1 || result.Released[0] != path {
		t.Fatalf("released = %v, want [%s]", result.Released, path)
	}
	if calls != 1 {
		t.Fatalf("unmount calls = %d, want 1", calls)
	}
}

func TestCleanupKcdNativeMountsFallsBackToForcedUnmount(t *testing.T) {
	path := kcdNativeMount("device-1")
	mounted := map[string]bool{path: true}
	var calls []string
	unmount := func(got string, force bool) ([]byte, error) {
		calls = append(calls, map[bool]string{true: "force", false: "normal"}[force])
		if !force {
			return []byte("busy"), errors.New("busy")
		}
		mounted[path] = false
		return nil, nil
	}

	result := cleanupKcdNativeMounts(
		[]mountEntry{{mountPoint: path, fsType: "webdav"}},
		unmount,
		func(got string) bool { return mounted[got] },
		true, nativeInstanceToken(),
	)
	if len(result.Failed) != 0 {
		t.Fatalf("unexpected failures: %+v", result.Failed)
	}
	if len(result.Released) != 1 || result.Released[0] != path {
		t.Fatalf("released = %v, want [%s]", result.Released, path)
	}
	if strings.Join(calls, ",") != "normal,force" {
		t.Fatalf("unmount calls = %v, want [normal force]", calls)
	}
}

func TestCleanupKcdNativeMountsReportsMountThatSurvivesBothAttempts(t *testing.T) {
	path := kcdNativeMount("device-1")
	mounted := map[string]bool{path: true}
	unmount := func(string, bool) ([]byte, error) {
		return []byte("resource busy"), errors.New("resource busy")
	}

	result := cleanupKcdNativeMounts(
		[]mountEntry{{mountPoint: path, fsType: "webdav"}},
		unmount,
		func(got string) bool { return mounted[got] },
		true, nativeInstanceToken(),
	)
	if len(result.Released) != 0 {
		t.Fatalf("unexpected release: %v", result.Released)
	}
	if len(result.Failed) != 1 {
		t.Fatalf("failed = %+v, want one failure", result.Failed)
	}
	failure := result.Failed[0]
	if failure.MountPoint != path {
		t.Fatalf("failure mount point = %q, want %q", failure.MountPoint, path)
	}
	if failure.Err == nil || !strings.Contains(failure.Err.Error(), "forced unmount") {
		t.Fatalf("failure error = %v, want forced unmount detail", failure.Err)
	}
	if !strings.Contains(failure.Output, "resource busy") {
		t.Fatalf("failure output = %q, want unmount output", failure.Output)
	}
}

func TestCleanupKcdNativeMountsStartupScope(t *testing.T) {
	t.Setenv("KCD_INSTANCE", "dev")
	devPath := kcdNativeMount("device-dev")
	t.Setenv("KCD_INSTANCE", "")
	mainPath := kcdNativeMount("device-main")
	legacyPath := "/Volumes/phone" + nativeVolumeSuffix("device-legacy")

	mounted := map[string]bool{devPath: true, mainPath: true, legacyPath: true}
	var calls []string
	unmount := func(path string, force bool) ([]byte, error) {
		if force {
			t.Fatalf("startup cleanup forced unmount of %s", path)
		}
		calls = append(calls, path)
		return []byte("busy"), errors.New("busy")
	}

	result := cleanupKcdNativeMounts(
		[]mountEntry{
			{mountPoint: devPath, fsType: "webdav"},
			{mountPoint: mainPath, fsType: "webdav"},
			{mountPoint: legacyPath, fsType: "webdav"},
		},
		unmount,
		func(path string) bool { return mounted[path] },
		false, "main",
	)

	if len(calls) != 2 || calls[0] != mainPath || calls[1] != legacyPath {
		t.Fatalf("unmount calls = %v, want only this instance's mounts", calls)
	}
	if !mounted[devPath] {
		t.Fatal("another instance's mount was released")
	}
	if len(result.Released) != 0 || len(result.Failed) != 2 {
		t.Fatalf("result = %+v, want two reported failures and no releases", result)
	}
}

func TestCleanupKcdNativeMountsIsIdempotentAndScoped(t *testing.T) {
	kcdPath := kcdNativeMount("device-1")
	otherPath := "/Volumes/Work"
	calls := 0
	unmount := func(string, bool) ([]byte, error) {
		calls++
		return nil, nil
	}
	mounted := func(path string) bool { return path == otherPath }

	result := cleanupKcdNativeMounts(
		[]mountEntry{
			{mountPoint: kcdPath, fsType: "webdav"},
			{mountPoint: otherPath, fsType: "webdav"},
			{mountPoint: "/tmp/not-a-mount", fsType: "webdav"},
		},
		unmount,
		mounted,
		false, nativeInstanceToken(),
	)
	if calls != 0 {
		t.Fatalf("unrelated mounts were unmounted %d times", calls)
	}
	if len(result.Released) != 0 || len(result.Failed) != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}

	// A second run against the same already-released list is a no-op.
	result = cleanupKcdNativeMounts(
		[]mountEntry{{mountPoint: kcdPath, fsType: "webdav"}},
		unmount,
		func(string) bool { return false },
		false, nativeInstanceToken(),
	)
	if len(result.Released) != 0 || len(result.Failed) != 0 {
		t.Fatalf("second cleanup should be a no-op: %+v", result)
	}
	if calls != 0 {
		t.Fatalf("second cleanup called unmount %d times", calls)
	}
}
