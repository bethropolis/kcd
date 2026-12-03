package sftp

import (
	"bufio"
	"io"
	"strings"
	"sync"
)

const defaultMountTablePath = "/proc/mounts"

var (
	mountTableMu   sync.RWMutex
	mountTablePath = defaultMountTablePath
)

func currentMountTablePath() string {
	mountTableMu.RLock()
	defer mountTableMu.RUnlock()
	return mountTablePath
}

type mountEntry struct {
	mountPoint string
	fsType     string
}

// mountExists reports whether the kernel holds a FUSE mount here, telling
// "nothing mounted" apart from "release failed" for Unmount's callers.
func mountExists(path string) bool {
	_, found := eachMount(func(mountPoint string) bool { return mountPoint == path })
	return found
}

// eachMount returns the first matching FUSE mount. Restricting filesystem
// types prevents adopting an unrelated same-named path for unmount.
func eachMount(match func(mountPoint string) bool) (string, bool) {
	mounts, err := systemMounts()
	if err != nil {
		return "", false
	}
	for _, mount := range mounts {
		if !isFuseFilesystem(mount.fsType) {
			continue
		}
		if match(mount.mountPoint) {
			return mount.mountPoint, true
		}
	}
	return "", false
}

func parseMountTable(r io.Reader) ([]mountEntry, error) {
	var mounts []mountEntry
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		mounts = append(mounts, mountEntry{
			mountPoint: unescapeMountPath(fields[1]),
			fsType:     fields[2],
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return mounts, nil
}

// unescapeMountPath reverses the kernel's octal escaping of whitespace in
// mountpoints (Getwd-style: space, tab, newline, backslash only).
func unescapeMountPath(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+3 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		var v byte
		switch {
		case s[i+1] >= '0' && s[i+1] <= '7' && s[i+2] >= '0' && s[i+2] <= '7' && s[i+3] >= '0' && s[i+3] <= '7':
			v = (s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0')
		default:
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(v)
		i += 3
	}
	return b.String()
}
