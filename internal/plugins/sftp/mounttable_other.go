//go:build !linux && !darwin

package sftp

import "os"

func systemMounts() ([]mountEntry, error) {
	f, err := os.Open(currentMountTablePath())
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseMountTable(f)
}

func isFuseFilesystem(fsType string) bool { return len(fsType) >= 4 && fsType[:4] == "fuse" }
