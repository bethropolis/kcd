package sftp

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// These helpers are deliberately platform-neutral so the naming and cleanup
// rules can be tested on every build host, not only on macOS.

var (
	volumeNamePattern      = regexp.MustCompile(`[^A-Za-z0-9._ -]+`)
	volumeHostPattern      = regexp.MustCompile(`[^a-z0-9]+`)
	nativeMountNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]+-kcd-[a-f0-9]{16}\.localhost$`)
	// Instanced volumes carry "-kcdinst-<token>" before the device suffix so
	// one daemon instance's startup cleanup cannot release another
	// instance's live mounts. Legacy names without the token belong to the
	// default instance.
	nativeInstancedMountNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]+-kcdinst-([a-z0-9-]+)-kcd-[a-f0-9]{16}\.localhost$`)
)

// defaultNativeInstance is the instance token for mounts created without
// KCD_INSTANCE set, including legacy mounts that predate instance tokens.
const defaultNativeInstance = "main"

// nativeInstanceToken returns the slug identifying this daemon instance in
// native volume names, derived from KCD_INSTANCE so it matches the
// directory isolation in internal/config.
func nativeInstanceToken() string {
	token := strings.ToLower(os.Getenv("KCD_INSTANCE"))
	token = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, token)
	token = strings.Trim(token, "-")
	if len(token) > 24 {
		token = strings.TrimRight(token[:24], "-")
	}
	if token == "" {
		return defaultNativeInstance
	}
	return token
}

func selectedVolumePath(body SftpBody, requested string) string {
	value := requested
	if value == "" {
		if len(body.MultiPaths) > 0 {
			value = body.MultiPaths[0]
		} else {
			// Some peers expose only "/" and no multi-path list. It is the
			// sole usable volume; rejecting it makes their SFTP unusable.
			value = body.Path
		}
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

func nativeVolumeHost(deviceName, deviceID string) string {
	name := strings.ToLower(safeVolumeName(deviceName))
	name = strings.Trim(volumeHostPattern.ReplaceAllString(name, "-"), "-")
	if name == "" {
		name = "phone"
	}
	if len(name) > 32 {
		name = strings.TrimRight(name[:32], "-")
	}
	return name + "-kcdinst-" + nativeInstanceToken() + nativeVolumeSuffix(deviceID)
}

// nativeVolumeSuffix is the stable, device-ID-derived tail of a native mount
// name, letting cleanup find a stale mount even when the daemon no longer
// remembers the device's display name.
func nativeVolumeSuffix(deviceID string) string {
	id := sha256.Sum256([]byte(deviceID))
	return fmt.Sprintf("-kcd-%x.localhost", id[:8])
}

// isKcdNativeMountPath reports whether path is a kcd-owned native volume for
// deviceID. It deliberately ignores whether a live WebDAV session exists.
func isKcdNativeMountPath(path, deviceID string) bool {
	if path == "" || deviceID == "" {
		return false
	}
	clean := filepath.Clean(path)
	return filepath.Dir(clean) == "/Volumes" &&
		strings.HasSuffix(filepath.Base(clean), nativeVolumeSuffix(deviceID))
}

// isKcdNativeMount scopes startup cleanup to the exact WebDAV names and
// location kcd creates under /Volumes. It must never match an unrelated
// WebDAV mount.
func isKcdNativeMount(mount mountEntry) bool {
	_, ok := mountInstanceToken(mount)
	return ok
}

// isKcdNativeMountForInstance is isKcdNativeMount plus an instance match: an
// empty instance matches any kcd mount (used by the device-scoped release
// before a fresh mount, which is an explicit takeover), while a named
// instance matches only its own volumes. Legacy volumes without a token
// belong to the default instance.
func isKcdNativeMountForInstance(mount mountEntry, instance string) bool {
	token, ok := mountInstanceToken(mount)
	if !ok {
		return false
	}
	return instance == "" || token == instance
}

// mountInstanceToken extracts the instance token from a kcd volume name and
// reports whether the mount is a kcd native mount at all.
func mountInstanceToken(mount mountEntry) (string, bool) {
	if mount.fsType != "webdav" {
		return "", false
	}
	clean := filepath.Clean(mount.mountPoint)
	if filepath.Dir(clean) != "/Volumes" {
		return "", false
	}
	base := filepath.Base(clean)
	if matches := nativeInstancedMountNamePattern.FindStringSubmatch(base); matches != nil {
		return matches[1], true
	}
	if nativeMountNamePattern.MatchString(base) {
		return defaultNativeInstance, true
	}
	return "", false
}

// kcdNativeMountsForDevice returns every kcd-owned WebDAV mount for a device.
// Only the stable device-ID hash suffix is matched, because the display-name
// prefix can change between sessions.
func kcdNativeMountsForDevice(mounts []mountEntry, deviceID string) []string {
	if deviceID == "" {
		return nil
	}
	suffix := nativeVolumeSuffix(deviceID)
	seen := make(map[string]bool)
	var result []string
	for _, mount := range mounts {
		if !isKcdNativeMount(mount) {
			continue
		}
		clean := filepath.Clean(mount.mountPoint)
		if !strings.HasSuffix(filepath.Base(clean), suffix) || seen[clean] {
			continue
		}
		seen[clean] = true
		result = append(result, clean)
	}
	return result
}
