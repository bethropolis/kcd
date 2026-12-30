//go:build linux

package sftp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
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
		if matchSSHFSCmdline(cmdline, mountPoint) {
			return pid, nil
		}
	}
	return 0, fmt.Errorf("%w for mount point %s", errSSHFSProcessNotFound, mountPoint)
}

// matchSSHFSCmdline reports whether a NUL-delimited /proc cmdline is an
// sshfs process for exactly mountPoint. Substring matching both ways is
// wrong: kcd-sftp-dev1 matches kcd-sftp-dev10, and any unrelated process
// mentioning both strings would be signalled.
func matchSSHFSCmdline(cmdline []byte, mountPoint string) bool {
	argv := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
	if len(argv) < 2 || filepath.Base(argv[0]) != "sshfs" {
		return false
	}
	for _, arg := range argv[1:] {
		if arg == mountPoint {
			return true
		}
	}
	return false
}

// waitProcessExit polls pid until it no longer exists. The sshfs daemon is
// not kcd's child (it reparented when it daemonized, or was adopted across
// a restart), so os.Process.Wait returns ECHILD immediately and cannot be
// used to observe its exit.
func waitProcessExit(pid int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			return false
		}
	}
}

func (p *SftpPlugin) unmountDarwin(deviceID, mountPoint string) error {
	return fmt.Errorf("sftp: macOS unmount path is unavailable for this build")
}
