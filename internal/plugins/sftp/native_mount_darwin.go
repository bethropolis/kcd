//go:build darwin

package sftp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/sysexec"
	"github.com/ebitengine/purego"
)

const cfUTF8Encoding = 0x08000100

// nativeMountTimeout bounds the synchronous NetFS mount call. A wedged
// NetFS/Finder negotiation must fail this mount (freeing the coalescing
// slot for a retry) instead of bricking the device's slot forever; the
// goroutine blocked inside the C call itself cannot be interrupted, but
// its result channel is buffered so it can still send and exit later.
const nativeMountTimeout = 30 * time.Second

type nativeMount struct {
	session  *sftpSession
	server   *http.Server
	listener net.Listener
}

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
	netFSOnce sync.Once
	netFS     *netFSAPI
	netFSErr  error
)

func loadNetFS() (*netFSAPI, error) {
	netFSOnce.Do(func() {
		// RegisterFunc can panic on ABI-incompatible signatures; convert
		// to the stored error instead of crashing the mount goroutine.
		defer func() {
			if recovered := recover(); recovered != nil {
				netFSErr = fmt.Errorf("sftp: bind NetFS symbols: %v", recovered)
			}
		}()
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
			symbol, err := purego.Dlsym(binding.lib, binding.name)
			if err != nil {
				netFSErr = fmt.Errorf("sftp: find %s: %w", binding.name, err)
				return
			}
			if symbol == 0 {
				netFSErr = fmt.Errorf("sftp: find %s: symbol not found", binding.name)
				return
			}
			purego.RegisterFunc(binding.fn, symbol)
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

func (p *SftpPlugin) mountNativeDarwin(ctx context.Context, dev device.Peer, body SftpBody, volumePath string, readOnly bool) (string, error) {
	if dev == nil {
		return "", errors.New("sftp: missing device")
	}
	// Credentials reach the plugin only from a paired device, but a mount is
	// expensive and trust-bearing, so refuse to proceed without that fact.
	if dev.State() != device.StatePaired {
		return "", errors.New("sftp: refusing native mount for an unpaired device")
	}
	deviceID, deviceName := dev.ID(), dev.Name()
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
	if _, err := validateSFTPCredentials(body); err != nil {
		return "", err
	}
	keepalive := time.Duration(p.cfg.KeepaliveIntervalSecs) * time.Second
	if keepalive <= 0 {
		keepalive = 20 * time.Second
	}
	missed := p.cfg.KeepaliveCount
	if missed <= 0 {
		missed = 3
	}

	// The first key is enrolled only after this paired-device mount has been
	// authorised; later dials, including session reconnects and later mounts,
	// must match the saved pin. The pin is persisted by the session only
	// after SSH authentication succeeds, so a failed handshake cannot
	// enroll a key. Persistence errors abort the dial.
	store := p.hostKeyPins()
	session, err := newSFTPSession(context.Background(), deviceID, body, store, keepalive, missed, p.logger)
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
	p.mu.Unlock()
	go func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			p.logger.Error("sftp: WebDAV server stopped unexpectedly", log.String("device_id", deviceID), log.Error(serveErr))
		}
	}()

	// A native mount is backed by this daemon's WebDAV server, so a mount
	// left by a previous session is inaccessible even if the kernel still
	// reports it. Release every match for this device, including one left
	// under an older display name, before NetFS mounts again.
	if err := p.releaseStaleNativeMounts(deviceID); err != nil {
		p.stopNativeMount(deviceID)
		return "", err
	}

	type netFSResult struct {
		path string
		err  error
	}
	resultCh := make(chan netFSResult, 1)
	go func() {
		path, mountErr := mountNetFS(serverURL, "", user, password)
		resultCh <- netFSResult{path: path, err: mountErr}
	}()
	var actual string
	select {
	case result := <-resultCh:
		if result.err != nil {
			p.stopNativeMount(deviceID)
			return "", result.err
		}
		actual = result.path
	case <-time.After(nativeMountTimeout):
		p.stopNativeMount(deviceID)
		return "", fmt.Errorf("sftp: NetFS mount timed out after %s", nativeMountTimeout)
	case <-ctx.Done():
		p.stopNativeMount(deviceID)
		return "", fmt.Errorf("sftp: NetFS mount aborted: %w", ctx.Err())
	}
	if err := waitForNativeMount(ctx, actual); err != nil {
		_, _ = runUnmountCommand(actual, true)
		p.stopNativeMount(deviceID)
		return "", err
	}
	p.mu.Lock()
	p.mountPoints[deviceID] = actual
	p.mountReadOnly[deviceID] = readOnly
	p.mu.Unlock()
	p.logger.Info("SFTP WebDAV mount ready", log.String("device_id", deviceID), log.String("mount_point", actual))
	p.publishMounted(deviceID, actual, remotePath)
	p.autoOpen(actual)
	return actual, nil
}

func randomMountCredentials() (string, string, error) {
	var bytes [32]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", "", fmt.Errorf("sftp: generate WebDAV credentials: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes[:16]), base64.RawURLEncoding.EncodeToString(bytes[16:]), nil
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

// CleanupStaleNativeMounts releases kcd-owned WebDAV mounts left by an
// earlier daemon session. It reports each outcome so startup can distinguish
// a released mount from one that survived. Startup scope is deliberately
// narrow: only this instance's volumes, and only a normal unmount — a forced
// release happens later, when a fresh mount for the device takes over.
func (p *SftpPlugin) CleanupStaleNativeMounts(ctx context.Context) NativeMountCleanup {
	if err := ctx.Err(); err != nil {
		return NativeMountCleanup{Failed: []NativeMountFailure{{Err: err}}}
	}
	mounts, err := systemMounts()
	if err != nil {
		p.logger.Warn("sftp: inspect mount table at startup", log.Error(err))
		return NativeMountCleanup{Failed: []NativeMountFailure{{Err: err}}}
	}

	result := cleanupKcdNativeMounts(mounts, runUnmountCommand, mountExists, false, nativeInstanceToken())
	for _, mountPoint := range result.Released {
		_ = os.Remove(mountPoint)
		p.logger.Info("sftp: stale native mount released", log.String("mount_point", mountPoint))
	}
	for _, failure := range result.Failed {
		p.logger.Warn("sftp: stale native mount cleanup failed",
			log.String("mount_point", failure.MountPoint),
			log.Error(failure.Err),
			log.String("output", failure.Output),
		)
	}
	return result
}

// releaseStaleNativeMounts removes every kcd-owned mount for a device before
// NetFS mounts again. Matching by the stable suffix also releases a mount left
// under an old display name; unrelated WebDAV mounts are never touched.
func (p *SftpPlugin) releaseStaleNativeMounts(deviceID string) error {
	mounts, err := systemMounts()
	if err != nil {
		return fmt.Errorf("sftp: inspect mounts before native mount: %w", err)
	}
	result := cleanupKcdNativeMountsForDevice(mounts, deviceID, runUnmountCommand, mountExists)
	if len(result.Failed) > 0 {
		failure := result.Failed[0]
		return fmt.Errorf("sftp: release stale native mount %s: %w", failure.MountPoint, failure.Err)
	}
	for _, released := range result.Released {
		_ = os.Remove(released)
		p.logger.Info("sftp: released stale native mount before remount", log.String("mount_point", released))
	}
	return nil
}

// nativeMountCandidate returns a kcd-owned /Volumes path for a device when the
// kernel still reports one. It matches only the stable device-ID suffix, so a
// mount left under an old display name is still found.
func (p *SftpPlugin) nativeMountCandidate(deviceID string) string {
	mounts, err := systemMounts()
	if err != nil {
		return ""
	}
	if paths := kcdNativeMountsForDevice(mounts, deviceID); len(paths) > 0 {
		return paths[0]
	}
	return ""
}
