//go:build darwin

package sftp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeWebDAVHandlerRequiresLoopbackHostAndCredentials(t *testing.T) {
	called := false
	handler := nativeWebDAVHandler("mount-user", "mount-secret", "127.0.0.1:43210", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))
	tests := []struct {
		name   string
		host   string
		user   string
		pass   string
		remote string
		want   int
	}{
		{name: "valid request", host: "127.0.0.1:43210", user: "mount-user", pass: "mount-secret", remote: "127.0.0.1:54000", want: http.StatusNoContent},
		{name: "missing auth", host: "127.0.0.1:43210", remote: "127.0.0.1:54000", want: http.StatusUnauthorized},
		{name: "wrong password", host: "127.0.0.1:43210", user: "mount-user", pass: "wrong", remote: "127.0.0.1:54000", want: http.StatusUnauthorized},
		{name: "wrong host", host: "localhost:43210", user: "mount-user", pass: "mount-secret", remote: "127.0.0.1:54000", want: http.StatusMisdirectedRequest},
		{name: "non-loopback client", host: "127.0.0.1:43210", user: "mount-user", pass: "mount-secret", remote: "192.0.2.4:54000", want: http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+tc.host+"/", nil)
			r.Host = tc.host
			r.RemoteAddr = tc.remote
			if tc.user != "" {
				r.SetBasicAuth(tc.user, tc.pass)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d want %d; body=%s", w.Code, tc.want, w.Body.String())
			}
			if called != (tc.want == http.StatusNoContent) {
				t.Fatalf("next handler called=%v for status %d", called, tc.want)
			}
		})
	}
}

func TestSelectedVolumePathRejectsTraversal(t *testing.T) {
	body := SftpBody{Path: "/storage/emulated/0", MultiPaths: []string{"/storage/emulated/0", "/storage/../private"}}
	if got := selectedVolumePath(body, ""); got != "/storage/emulated/0" {
		t.Fatalf("default volume=%q", got)
	}
	if got := selectedVolumePath(body, "/storage/../private"); got != "" {
		t.Fatalf("traversal volume accepted: %q", got)
	}
}

func TestNativeVolumeHostIsDeterministicAndIdentifiable(t *testing.T) {
	t.Setenv("KCD_INSTANCE", "")
	deviceID := "a1b2c3d4_e5f6_7890_abcd_ef1234567890"
	host := nativeVolumeHost("My Phone", deviceID)
	if host != nativeVolumeHost("My Phone", deviceID) {
		t.Fatal("native volume host changed for the same device")
	}
	if !nativeMountNamePattern.MatchString(host) || !strings.HasPrefix(host, "my-phone-kcdinst-main-kcd-") {
		t.Fatalf("native volume host = %q", host)
	}
}

func TestMountedPathDoesNotAdoptStaleNativeVolume(t *testing.T) {
	deviceID := "a1b2c3d4_e5f6_7890_abcd_ef1234567890"
	p := newTestPlugin(t, t.TempDir())
	p.deviceNames[deviceID] = "My Phone"
	mountPath := filepath.Join("/Volumes", nativeVolumeHost("My Phone", deviceID))
	useFakeMountTable(t, "webdav "+mountPath+" webdav rw 0 0\n")
	if got := p.MountedPath(deviceID); got != "" {
		t.Fatalf("MountedPath()=%q, want no adoption without a live WebDAV session", got)
	}
	// The stale mount is still identifiable so disconnect/unpair can release it.
	if got := p.nativeMountCandidate(deviceID); got != mountPath {
		t.Fatalf("nativeMountCandidate()=%q, want %q", got, mountPath)
	}
}

func TestMountedPathIgnoresCachedNativeVolumeWithoutLiveSession(t *testing.T) {
	deviceID := "a1b2c3d4_e5f6_7890_abcd_ef1234567890"
	p := newTestPlugin(t, t.TempDir())
	mountPath := filepath.Join("/Volumes", nativeVolumeHost("My Phone", deviceID))
	useFakeMountTable(t, "webdav "+mountPath+" webdav rw 0 0\n")
	p.mountPoints[deviceID] = mountPath

	// The process-owned WebDAV server is gone, so a reconnect must not see a
	// live mount left in the cache and show Unmount.
	if got := p.MountedPath(deviceID); got != "" {
		t.Fatalf("MountedPath()=%q, want no cached native mount without a live session", got)
	}
}

func TestMountedPathClearsCachedNativeVolumeWhenKernelDropped(t *testing.T) {
	deviceID := "a1b2c3d4_e5f6_7890_abcd_ef1234567890"
	p := newTestPlugin(t, t.TempDir())
	mountPath := filepath.Join("/Volumes", nativeVolumeHost("My Phone", deviceID))
	useFakeMountTable(t, "proc /proc proc rw 0 0\n")
	p.mountPoints[deviceID] = mountPath

	if got := p.MountedPath(deviceID); got != "" {
		t.Fatalf("MountedPath()=%q, want empty after the kernel dropped the mount", got)
	}
	if _, cached := p.mountPoints[deviceID]; cached {
		t.Fatal("stale native cache entry was not cleared")
	}
}

func TestNativeMountCandidateFindsMountWithoutDeviceName(t *testing.T) {
	deviceID := "a1b2c3d4_e5f6_7890_abcd_ef1234567890"
	p := newTestPlugin(t, t.TempDir())
	mountPath := filepath.Join("/Volumes", nativeVolumeHost("My Phone", deviceID))
	useFakeMountTable(t, "webdav "+mountPath+" webdav rw 0 0\n")

	// A daemon restart loses deviceNames; the device-ID hash suffix still
	// identifies the kcd-owned mount so unpair can release it.
	if got := p.nativeMountCandidate(deviceID); got != mountPath {
		t.Fatalf("nativeMountCandidate()=%q, want %q", got, mountPath)
	}
	if got := p.nativeMountCandidate("another-device"); got != "" {
		t.Fatalf("nativeMountCandidate(other)=%q, want no match", got)
	}
}

func TestSafeVolumeName(t *testing.T) {
	for input, want := range map[string]string{"My Phone": "My Phone", "../phone": "phone", "---": "Phone"} {
		if got := safeVolumeName(input); got != want {
			t.Errorf("safeVolumeName(%q)=%q want %q", input, got, want)
		}
	}
}
