//go:build linux

package sftp

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func findSSHFSPID(mountPoint string) (int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, fmt.Errorf("read /proc: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if strings.Contains(string(cmdline), mountPoint) && strings.Contains(string(cmdline), "sshfs") {
			return pid, nil
		}
	}
	return 0, fmt.Errorf("%w for mount point %s", errSSHFSProcessNotFound, mountPoint)
}

func (p *SftpPlugin) unmountDarwin(deviceID, mountPoint string) error {
	return fmt.Errorf("sftp: macOS unmount path is unavailable for this build")
}
