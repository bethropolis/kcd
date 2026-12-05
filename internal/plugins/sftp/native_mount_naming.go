package sftp

import (
	"crypto/sha256"
	"fmt"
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
)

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
	if len(name) > 48 {
		name = strings.TrimRight(name[:48], "-")
	}
	return name + nativeVolumeSuffix(deviceID)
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
	if mount.fsType != "webdav" {
		return false
	}
	clean := filepath.Clean(mount.mountPoint)
	return filepath.Dir(clean) == "/Volumes" && nativeMountNamePattern.MatchString(filepath.Base(clean))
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
