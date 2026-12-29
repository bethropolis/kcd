//go:build !linux && !darwin

package sftp

import (
	"fmt"
	"time"
)

func findSSHFSPID(mountPoint string) (int, error) {
	return 0, fmt.Errorf("find sshfs process for %s: unsupported operating system", mountPoint)
}

// waitProcessExit has no process table to poll on unsupported platforms;
// reporting exited keeps the untagged unmount path compiling and mirrors
// "nothing to wait for" semantics.
func waitProcessExit(int, time.Duration) bool { return true }

func (p *SftpPlugin) unmountDarwin(deviceID, mountPoint string) error {
	return fmt.Errorf("sftp: macOS unmount path is unavailable for this build")
}
