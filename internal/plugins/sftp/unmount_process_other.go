//go:build !linux && !darwin

package sftp

import "fmt"

func findSSHFSPID(mountPoint string) (int, error) {
	return 0, fmt.Errorf("find sshfs process for %s: unsupported operating system", mountPoint)
}

func (p *SftpPlugin) unmountDarwin(deviceID, mountPoint string) error {
	return fmt.Errorf("sftp: macOS unmount path is unavailable for this build")
}
