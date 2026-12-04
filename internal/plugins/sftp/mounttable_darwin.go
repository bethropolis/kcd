//go:build darwin

package sftp

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

const maxSystemMounts = 8192

func systemMounts() ([]mountEntry, error) {
	path := currentMountTablePath()
	if path != defaultMountTablePath {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return parseMountTable(f)
	}

	// MNT_NOWAIT avoids blocking while a network or FUSE filesystem is busy.
	count, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil, fmt.Errorf("sftp: count mounted filesystems: %w", err)
	}
	if count > maxSystemMounts {
		return nil, fmt.Errorf("sftp: mounted filesystem count %d exceeds limit %d", count, maxSystemMounts)
	}
	stats := make([]unix.Statfs_t, count+1)
	n, err := unix.Getfsstat(stats, unix.MNT_NOWAIT)
	if err != nil {
		return nil, fmt.Errorf("sftp: read mounted filesystems: %w", err)
	}
	if n > len(stats) {
		return nil, fmt.Errorf("sftp: mount table changed while reading")
	}

	mounts := make([]mountEntry, 0, n)
	for _, stat := range stats[:n] {
		mounts = append(mounts, mountEntry{
			mountPoint: unix.ByteSliceToString(stat.Mntonname[:]),
			fsType:     unix.ByteSliceToString(stat.Fstypename[:]),
		})
	}
	return mounts, nil
}

func isFuseFilesystem(fsType string) bool {
	return fsType == "macfuse" || fsType == "osxfuse" ||
		fsType == "fuse.sshfs" || fsType == "webdav" ||
		len(fsType) > len("macfuse_") && fsType[:len("macfuse_")] == "macfuse_"
}
