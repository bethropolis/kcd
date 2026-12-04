//go:build darwin

package sftp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/sysexec"
	"github.com/ebitengine/purego"
	"golang.org/x/crypto/ssh"
)

const cfUTF8Encoding = 0x08000100

type netFSAPI struct {
	createString   func(unsafe.Pointer, unsafe.Pointer, uint32) uintptr
	createURL      func(uintptr, uintptr, uintptr) uintptr
	createFileURL  func(uintptr, uintptr, int32, bool) uintptr
	release        func(uintptr)
	getCount       func(uintptr) int64
	getValue       func(uintptr, int64) uintptr
	getCString     func(uintptr, unsafe.Pointer, int64, uint32) bool
	createDict     func(uintptr, int64, uintptr, uintptr) uintptr
	createNumber   func(uintptr, int32, unsafe.Pointer) uintptr
	setDictValue   func(uintptr, uintptr, uintptr)
	mount          func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, *uintptr) int32
	keyCallbacks   uintptr
	valueCallbacks uintptr
	booleanTrue    uintptr
}

var (
	netFSOnce              sync.Once
	netFS                  *netFSAPI
	netFSErr               error
	volumeNamePattern      = regexp.MustCompile(`[^A-Za-z0-9._ -]+`)
	volumeHostPattern      = regexp.MustCompile(`[^a-z0-9]+`)
	nativeMountNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]+-kcd-[a-f0-9]{16}\.localhost$`)
)

func loadNetFS() (*netFSAPI, error) {
	netFSOnce.Do(func() {
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			netFSErr = err
			return
		}
		framework, err := purego.Dlopen("/System/Library/Frameworks/NetFS.framework/NetFS", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			netFSErr = err
			return
		}
		api := new(netFSAPI)
		for _, binding := range []struct {
			lib  uintptr
			name string
			fn   any
		}{
			{cf, "CFStringCreateWithCString", &api.createString}, {cf, "CFURLCreateWithString", &api.createURL},
			{cf, "CFURLCreateWithFileSystemPath", &api.createFileURL}, {cf, "CFRelease", &api.release},
			{cf, "CFArrayGetCount", &api.getCount}, {cf, "CFArrayGetValueAtIndex", &api.getValue},
			{cf, "CFStringGetCString", &api.getCString}, {cf, "CFDictionaryCreateMutable", &api.createDict},
			{cf, "CFDictionarySetValue", &api.setDictValue}, {cf, "CFNumberCreate", &api.createNumber},
			{framework, "NetFSMountURLSync", &api.mount},
		} {
			purego.RegisterLibFunc(binding.fn, binding.lib, binding.name)
		}
		api.keyCallbacks, netFSErr = purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
		if netFSErr != nil {
			return
		}
		api.valueCallbacks, netFSErr = purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
		if netFSErr != nil {
			return
		}
		one := int8(1)
		api.booleanTrue = api.createNumber(0, 1, unsafe.Pointer(&one))
		if api.booleanTrue == 0 {
			netFSErr = errors.New("CoreFoundation could not create loopback option")
			return
		}
		netFS = api
	})
	return netFS, netFSErr
}

func (a *netFSAPI) cfString(value string) (uintptr, error) {
	ptr, err := syscall.BytePtrFromString(value)
	if err != nil {
		return 0, err
	}
	ref := a.createString(nil, unsafe.Pointer(ptr), cfUTF8Encoding)
	runtime.KeepAlive(ptr)
	if ref == 0 {
		return 0, errors.New("CoreFoundation could not create a string")
	}
	return ref, nil
}

func (a *netFSAPI) cfURL(value string, filePath bool) (uintptr, error) {
	text, err := a.cfString(value)
	if err != nil {
		return 0, err
	}
	defer a.release(text)
	var result uintptr
	if filePath {
		result = a.createFileURL(0, text, 0, true)
	} else {
		result = a.createURL(0, text, 0)
	}
	if result == 0 {
		return 0, errors.New("CoreFoundation could not create a URL")
	}
	return result, nil
}

func (a *netFSAPI) setString(dict uintptr, key, value string) error {
	k, err := a.cfString(key)
	if err != nil {
		return err
	}
	defer a.release(k)
	v, err := a.cfString(value)
	if err != nil {
		return err
	}
	defer a.release(v)
	a.setDictValue(dict, k, v)
	return nil
}

func mountNetFS(serverURL, mountPath, user, password string) (string, error) {
	a, err := loadNetFS()
	if err != nil {
		return "", fmt.Errorf("sftp: load macOS NetFS: %w", err)
	}
	remote, err := a.cfURL(serverURL, false)
	if err != nil {
		return "", err
	}
	defer a.release(remote)
	var local uintptr
	if mountPath != "" {
		local, err = a.cfURL(mountPath, true)
		if err != nil {
			return "", err
		}
		defer a.release(local)
	}
	username, err := a.cfString(user)
	if err != nil {
		return "", err
	}
	defer a.release(username)
	secret, err := a.cfString(password)
	if err != nil {
		return "", err
	}
	defer a.release(secret)
	options := a.createDict(0, 0, a.keyCallbacks, a.valueCallbacks)
	if options == 0 {
		return "", errors.New("sftp: create NetFS options failed")
	}
	defer a.release(options)
	if err := a.setString(options, "UIOption", "NoUI"); err != nil {
		return "", err
	}
	allowKey, err := a.cfString("AllowLoopback")
	if err != nil {
		return "", err
	}
	defer a.release(allowKey)
	a.setDictValue(options, allowKey, a.booleanTrue)
	mountOptions := a.createDict(0, 0, a.keyCallbacks, a.valueCallbacks)
	if mountOptions == 0 {
		return "", errors.New("sftp: create NetFS mount options failed")
	}
	defer a.release(mountOptions)
	flagsKey, err := a.cfString("MountFlags")
	if err != nil {
		return "", err
	}
	defer a.release(flagsKey)
	var points uintptr
	status := a.mount(remote, local, username, secret, options, mountOptions, &points)
	if status != 0 {
		return "", fmt.Errorf("sftp: NetFSMountURLSync returned %d", status)
	}
	if points == 0 {
		return "", errors.New("sftp: NetFSMountURLSync returned no mountpoints")
	}
	defer a.release(points)
	if a.getCount(points) < 1 {
		return "", errors.New("sftp: NetFSMountURLSync returned no mountpoints")
	}
	buffer := make([]byte, 4096)
	if !a.getCString(a.getValue(points, 0), unsafe.Pointer(&buffer[0]), int64(len(buffer)), cfUTF8Encoding) {
		return "", errors.New("sftp: read NetFS mountpoint failed")
	}
	return strings.TrimRight(string(buffer), "\x00"), nil
}

func (p *SftpPlugin) mountNativeDarwin(ctx context.Context, deviceID, deviceName string, body SftpBody, volumePath string, readOnly bool) (string, error) {
	if !protocol.ValidDeviceID(deviceID) {
		return "", errors.New("sftp: refusing invalid device ID")
	}
	p.mu.Lock()
	p.deviceNames[deviceID] = deviceName
	p.mu.Unlock()
	if existing := p.MountedPath(deviceID); existing != "" {
		p.autoOpen(existing)
		return existing, nil
	}
	remotePath := selectedVolumePath(body, volumePath)
	if remotePath == "" {
		return "", errors.New("sftp: phone did not provide a browsable storage volume")
	}
	_, err := validateSFTPCredentials(body)
	if err != nil {
		return "", err
	}
	mountPath := ""
	keepalive := time.Duration(p.cfg.KeepaliveIntervalSecs) * time.Second
	if keepalive <= 0 {
		keepalive = 20 * time.Second
	}
	missed := p.cfg.KeepaliveCount
	if missed <= 0 {
		missed = 3
	}
	var keyMu sync.Mutex
	var firstKey []byte
	verify := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		encoded := key.Marshal()
		keyMu.Lock()
		defer keyMu.Unlock()
		if firstKey == nil {
			firstKey = append([]byte(nil), encoded...)
			p.logger.Info("sftp: pinned SSH host key for this mount", log.String("device_id", deviceID), log.String("host_key_fp", ssh.FingerprintSHA256(key)))
			return nil
		}
		if subtle.ConstantTimeCompare(firstKey, encoded) != 1 {
			return errors.New("sftp: SSH host key changed during mount")
		}
		return nil
	}
	session, err := newSFTPSession(context.Background(), deviceID, body, verify, keepalive, missed, p.logger)
	if err != nil {
		return "", err
	}
	fs, err := newSFTPWebDAVFS(sftpSessionFileSystemClient{session: session}, remotePath, readOnly)
	if err != nil {
		_ = session.Close()
		return "", err
	}
	user, password, err := randomMountCredentials()
	if err != nil {
		_ = session.Close()
		return "", err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		_ = session.Close()
		_ = os.Remove(mountPath)
		return "", fmt.Errorf("sftp: listen for WebDAV: %w", err)
	}
	addr := listener.Addr().(*net.TCPAddr)
	serverHost := nativeVolumeHost(deviceName, deviceID)
	expectedHost := net.JoinHostPort(serverHost, strconv.Itoa(addr.Port))
	serverURL := "http://" + expectedHost + "/"
	handler := nativeWebDAVHandler(user, password, expectedHost, newWebDAVHandler(fs, readOnly))
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	native := &nativeMount{session: session, server: server, listener: listener}
	p.mu.Lock()
	p.nativeMounts[deviceID] = native
	p.deviceNames[deviceID] = deviceName
	p.mu.Unlock()
	go func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			p.logger.Error("sftp: WebDAV server stopped unexpectedly", log.String("device_id", deviceID), log.Error(serveErr))
		}
	}()
	actual, err := mountNetFS(serverURL, "", user, password)
	if err != nil {
		_ = server.Close()
		_ = session.Close()
		p.mu.Lock()
		delete(p.nativeMounts, deviceID)
		p.mu.Unlock()
		return "", err
	}
	if actual != mountPath {
		mountPath = actual
	}
	if err := waitForNativeMount(ctx, mountPath); err != nil {
		_, _ = runUnmountCommand(mountPath, true)
		_ = server.Close()
		_ = session.Close()
		p.mu.Lock()
		delete(p.nativeMounts, deviceID)
		p.mu.Unlock()
		return "", err
	}
	p.mu.Lock()
	p.mountPoints[deviceID] = mountPath
	p.mountReadOnly[deviceID] = readOnly
	p.mu.Unlock()
	p.logger.Info("SFTP WebDAV mount ready", log.String("device_id", deviceID), log.String("mount_point", mountPath))
	p.publishMounted(deviceID, mountPath, remotePath)
	p.autoOpen(mountPath)
	return mountPath, nil
}

func selectedVolumePath(body SftpBody, requested string) string {
	value := requested
	if value == "" && len(body.MultiPaths) > 0 {
		value = body.MultiPaths[0]
	}
	if value == "" && body.Path != "/" {
		value = body.Path
	}
	if value == "" || !path.IsAbs(value) || hasDotDotComponent(value) {
		return ""
	}
	return path.Clean(value)
}

func safeVolumeName(name string) string {
	name = strings.TrimSpace(volumeNamePattern.ReplaceAllString(name, ""))
	name = strings.Trim(name, " .-")
	if len(name) > 80 {
		name = name[:80]
	}
	if name == "" {
		return "Phone"
	}
	return name
}

func randomMountCredentials() (string, string, error) {
	var bytes [32]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", "", fmt.Errorf("sftp: generate WebDAV credentials: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes[:16]), base64.RawURLEncoding.EncodeToString(bytes[16:]), nil
}

func nativeVolumeHost(deviceName, deviceID string) string {
	name := strings.ToLower(safeVolumeName(deviceName))
	name = strings.Trim(volumeHostPattern.ReplaceAllString(name, "-"), "-")
	if name == "" {
		name = "phone"
	}
	if len(name) > 48 {
		name = strings.TrimRight(name[:48], "-")
	}
	id := sha256.Sum256([]byte(deviceID))
	return fmt.Sprintf("%s-kcd-%x.localhost", name, id[:8])
}

func nativeWebDAVHandler(user, password, expectedHost string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != expectedHost || r.URL.Host != "" && r.URL.Host != r.Host {
			http.Error(w, "invalid host", http.StatusMisdirectedRequest)
			return
		}
		remote, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(remote)
		if err != nil || ip == nil || !ip.IsLoopback() {
			http.Error(w, "loopback only", http.StatusForbidden)
			return
		}
		gotUser, gotPassword, ok := r.BasicAuth()
		userOK := subtle.ConstantTimeCompare([]byte(gotUser), []byte(user)) == 1
		passOK := subtle.ConstantTimeCompare([]byte(gotPassword), []byte(password)) == 1
		if !ok || !userOK || !passOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="kcd"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func waitForNativeMount(ctx context.Context, mountPath string) error {
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if mountExists(mountPath) {
			if _, err := os.ReadDir(mountPath); err == nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("sftp: waiting for WebDAV mount: %w", ctx.Err())
		case <-deadline.C:
			return errors.New("sftp: WebDAV mount did not appear readable in the kernel mount table")
		case <-ticker.C:
		}
	}
}

func runUnmountCommand(path string, force bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if force {
		return sysexec.Run(ctx, "diskutil", "unmount", "force", path)
	}
	return sysexec.Run(ctx, "umount", path)
}

func (p *SftpPlugin) stopNativeMount(deviceID string) {
	p.mu.Lock()
	native := p.nativeMounts[deviceID]
	delete(p.nativeMounts, deviceID)
	p.mu.Unlock()
	if native != nil {
		_ = native.server.Close()
		_ = native.listener.Close()
		_ = native.session.Close()
	}
}

func (p *SftpPlugin) CleanupStaleNativeMounts(ctx context.Context) {
	mounts, err := systemMounts()
	if err != nil {
		p.logger.Warn("sftp: inspect mount table at startup", log.Error(err))
		return
	}
	for _, mount := range mounts {
		if mount.fsType != "webdav" {
			continue
		}
		clean := filepath.Clean(mount.mountPoint)
		if filepath.Dir(clean) != "/Volumes" || !nativeMountNamePattern.MatchString(filepath.Base(clean)) {
			continue
		}
		out, e := runUnmountCommand(clean, false)
		if e != nil {
			out, e = runUnmountCommand(clean, true)
		}
		if e != nil {
			p.logger.Warn("sftp: stale native mount cleanup failed", log.String("mount_point", clean), log.Error(e), log.String("output", strings.TrimSpace(string(out))))
			continue
		}
		_ = os.Remove(clean)
		p.logger.Info("sftp: stale native mount released", log.String("mount_point", clean))
	}
}
