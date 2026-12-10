package sftp

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// NativeMountCleanup reports what startup cleanup actually achieved. Callers
// use it to distinguish a released mount from one that survived both normal
// and forced unmount attempts.
type NativeMountCleanup struct {
	Released []string
	Failed   []NativeMountFailure
}

// NativeMountFailure describes a kcd-owned native mount that is still present.
type NativeMountFailure struct {
	MountPoint string
	Output     string
	Err        error
}

// cleanupKcdNativeMounts tries a normal unmount, then a forced one when
// force is set, and re-checks the kernel mount table between attempts. The
// injectable functions keep the decision logic testable without touching a
// real mount table or running diskutil. Startup cleanup passes force=false
// and this instance's token, so starting a daemon never force-releases a
// mount another instance may still be serving; a fresh mount for a device
// passes force=true and an empty instance to take over that device's mounts.
func cleanupKcdNativeMounts(
	mounts []mountEntry,
	unmount func(path string, force bool) ([]byte, error),
	mounted func(path string) bool,
	force bool,
	instance string,
) NativeMountCleanup {
	var result NativeMountCleanup
	for _, mount := range mounts {
		if !isKcdNativeMountForInstance(mount, instance) {
			continue
		}
		mountPoint := filepath.Clean(mount.mountPoint)
		// Idempotent: a mount already released by an earlier run is not an
		// error and must not be unmounted again.
		if !mounted(mountPoint) {
			continue
		}

		normalOut, normalErr := unmount(mountPoint, false)
		if !mounted(mountPoint) {
			result.Released = append(result.Released, mountPoint)
			continue
		}

		failure := NativeMountFailure{
			MountPoint: mountPoint,
			Output:     strings.TrimSpace(string(normalOut)),
		}
		switch {
		case force:
			forcedOut, forcedErr := unmount(mountPoint, true)
			if !mounted(mountPoint) {
				result.Released = append(result.Released, mountPoint)
				continue
			}
			failure.Output = joinUnmountOutput(normalOut, forcedOut)
			switch {
			case normalErr != nil && forcedErr != nil:
				failure.Err = fmt.Errorf("normal unmount: %v; forced unmount: %w", normalErr, forcedErr)
			case forcedErr != nil:
				failure.Err = fmt.Errorf("forced unmount: %w", forcedErr)
			case normalErr != nil:
				failure.Err = fmt.Errorf("normal unmount: %w", normalErr)
			default:
				failure.Err = errors.New("mount remained after normal and forced unmount")
			}
		case normalErr != nil:
			failure.Err = fmt.Errorf("sftp: unmount %s: %w", mountPoint, normalErr)
		default:
			failure.Err = errors.New("mount remained after unmount")
		}
		result.Failed = append(result.Failed, failure)
	}
	return result
}

// cleanupKcdNativeMountsForDevice releases every kcd-owned native mount whose
// stable suffix belongs to deviceID, including mounts left under an old device
// name.
func cleanupKcdNativeMountsForDevice(
	mounts []mountEntry,
	deviceID string,
	unmount func(path string, force bool) ([]byte, error),
	mounted func(path string) bool,
) NativeMountCleanup {
	paths := kcdNativeMountsForDevice(mounts, deviceID)
	entries := make([]mountEntry, 0, len(paths))
	for _, mountPoint := range paths {
		entries = append(entries, mountEntry{mountPoint: mountPoint, fsType: "webdav"})
	}
	return cleanupKcdNativeMounts(entries, unmount, mounted, true, "")
}

func joinUnmountOutput(normal, forced []byte) string {
	parts := make([]string, 0, 2)
	if text := strings.TrimSpace(string(normal)); text != "" {
		parts = append(parts, text)
	}
	if text := strings.TrimSpace(string(forced)); text != "" {
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n")
}
