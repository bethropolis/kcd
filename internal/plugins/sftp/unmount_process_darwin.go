//go:build darwin

package sftp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/sysexec"
)

func findSSHFSPID(mountPoint string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := sysexec.Output(ctx, "ps", "-axo", "pid=,command=", "-ww")
	if err != nil {
		return 0, fmt.Errorf("sftp: list processes: %w", err)
	}
	return parseSSHFSPID(string(out), mountPoint)
}

func parseSSHFSPID(output, mountPoint string) (int, error) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		pidEnd := strings.Index(line, fields[0]) + len(fields[0])
		commandLine := strings.TrimSpace(line[pidEnd:])
		commandLine = strings.TrimSpace(commandLine)
		commandFields := strings.Fields(commandLine)
		if len(commandFields) == 0 || filepath.Base(commandFields[0]) != "sshfs" || !hasExactCommandArgument(commandLine, mountPoint) {
			continue
		}
		return pid, nil
	}
	return 0, fmt.Errorf("%w for mount point %s", errSSHFSProcessNotFound, mountPoint)
}

func hasExactCommandArgument(commandLine, argument string) bool {
	for offset := 0; offset < len(commandLine); {
		rel := strings.Index(commandLine[offset:], argument)
		if rel < 0 {
			return false
		}
		start := offset + rel
		end := start + len(argument)
		beforeOK := start == 0 || commandLine[start-1] == ' '
		afterOK := end == len(commandLine) || commandLine[end] == ' '
		if beforeOK && afterOK {
			return true
		}
		offset = start + 1
	}
	return false
}

func (p *SftpPlugin) unmountDarwin(deviceID, mountPoint string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p.logger.Info("unmounting SFTP share", log.String("mount_point", mountPoint))

	out, err := sysexec.Run(ctx, "umount", mountPoint)
	if err == nil || !mountExists(mountPoint) {
		p.finishUnmount(deviceID, mountPoint)
		return nil
	}
	detail := strings.TrimSpace(string(out))
	if mountFilesystemType(mountPoint) == "webdav" {
		forced, forceErr := sysexec.Run(ctx, "diskutil", "unmount", "force", mountPoint)
		if forceErr == nil || !mountExists(mountPoint) {
			p.finishUnmount(deviceID, mountPoint)
			return nil
		}
		return fmt.Errorf("sftp: WebDAV umount failed (%s); forced unmount failed: %w: %s", detail, forceErr, strings.TrimSpace(string(forced)))
	}

	pid, processErr := findSSHFSPID(mountPoint)
	if processErr != nil && !errors.Is(processErr, errSSHFSProcessNotFound) {
		return fmt.Errorf("sftp: unmount %s with umount failed (%s), and process lookup failed: %w", mountPoint, detail, processErr)
	}
	processGone := pid == 0
	if pid > 0 {
		proc, findErr := os.FindProcess(pid)
		if findErr != nil {
			return fmt.Errorf("sftp: find sshfs process %d: %w", pid, findErr)
		}
		if signalErr := proc.Signal(syscall.SIGTERM); signalErr != nil && !errors.Is(signalErr, syscall.ESRCH) {
			return fmt.Errorf("sftp: stop sshfs process %d: %w", pid, signalErr)
		}
		processGone = waitProcessExit(pid, 3*time.Second)
		if !processGone {
			return fmt.Errorf("sftp: sshfs process %d did not stop; mount remains at %s", pid, mountPoint)
		}
		out, err = sysexec.Run(ctx, "umount", mountPoint)
		if err == nil || !mountExists(mountPoint) {
			p.finishUnmount(deviceID, mountPoint)
			return nil
		}
		detail = strings.TrimSpace(string(out))
	}

	if !processGone {
		return fmt.Errorf("sftp: refusing forced unmount while sshfs may still be active at %s", mountPoint)
	}
	out, err = sysexec.Run(ctx, "diskutil", "unmount", "force", mountPoint)
	if err == nil || !mountExists(mountPoint) {
		p.finishUnmount(deviceID, mountPoint)
		return nil
	}
	return fmt.Errorf("sftp: umount failed (%s); diskutil unmount force failed: %w: %s",
		detail, err, strings.TrimSpace(string(out)))
}

func mountFilesystemType(path string) string {
	mounts, err := systemMounts()
	if err != nil {
		return ""
	}
	for _, mount := range mounts {
		if mount.mountPoint == path {
			return mount.fsType
		}
	}
	return ""
}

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
