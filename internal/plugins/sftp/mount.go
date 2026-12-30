package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/sysexec"
)

// sshUserPattern allows generated Android SFTP usernames while rejecting
// anything starting with '-': sshfs would parse that as an option flag,
// yielding local command execution.
var sshUserPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// sshHostPattern allows IPs (validated separately) and plain hostnames;
// flags, spaces, metachars, and userinfo are rejected.
var sshHostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

// buildSSHFSArgs validates remote parameters into sshfs argv. No validated
// value begins with '-', which is what keeps option parsing from reading
// remote input as flags on sshfs versions without "--" support.
func buildSSHFSArgs(body SftpBody, remotePath, mountPoint, knownHostsPath string, uid, gid int, keepaliveInterval, keepaliveCount int, extraOpts []string, readOnly bool) ([]string, error) {
	return buildSSHFSArgsForOS(runtime.GOOS, body, remotePath, mountPoint, knownHostsPath, uid, gid, keepaliveInterval, keepaliveCount, extraOpts, readOnly)
}

func buildSSHFSArgsForOS(goos string, body SftpBody, remotePath, mountPoint, knownHostsPath string, uid, gid int, keepaliveInterval, keepaliveCount int, extraOpts []string, readOnly bool) ([]string, error) {
	port, err := validateSFTPCredentials(SftpBody{IP: body.IP, Port: body.Port, User: body.User})
	if err != nil {
		return nil, err
	}
	if knownHostsPath == "" {
		return nil, fmt.Errorf("sftp: refusing sshfs mount without a known-hosts file (host-key verification is required)")
	}
	if remotePath == "" || strings.HasPrefix(remotePath, "-") {
		return nil, fmt.Errorf("sftp: refusing suspicious remote path %q", remotePath)
	}
	remotePath = filepath.Clean(remotePath)
	remoteRoot := fmt.Sprintf("%s@%s:%s", body.User, body.IP, remotePath)

	args := []string{
		remoteRoot,
		mountPoint,
		"-p", strconv.Itoa(port),
		"-s",
		"-F", "/dev/null",
		"-o", "password_stdin",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + knownHostsPath,
		"-o", "reconnect",
		"-o", "ServerAliveInterval=" + strconv.Itoa(keepaliveInterval),
		"-o", "ServerAliveCountMax=" + strconv.Itoa(keepaliveCount),
		"-o", "auto_cache",
		"-o", "uid=" + strconv.Itoa(uid),
		"-o", "gid=" + strconv.Itoa(gid),
	}
	if goos != "darwin" {
		args = append(args, "-o", "kernel_cache")
	}

	// Read-only is set before ExtraSshfsOpts so an explicit operator override
	// in the config can still force a writable mount.
	if readOnly {
		args = append(args, "-o", "ro")
	}

	// ExtraSshfsOpts comes from the local operator config, not the phone.
	// Host-key options are filtered out: they would silently downgrade the
	// per-device pinning above (ssh takes the last value for these).
	for _, opt := range extraOpts {
		if isHostKeySSHFOption(opt) {
			continue
		}
		args = append(args, "-o", opt)
	}
	return args, nil
}

// isHostKeySSHFOption reports whether an operator sshfs option sets SSH
// host-key trust, which the per-device pin must always control.
func isHostKeySSHFOption(opt string) bool {
	opt = strings.ToLower(strings.TrimSpace(opt))
	opt = strings.TrimPrefix(opt, "-o")
	for _, name := range []string{"stricthostkeychecking=", "userknownhostsfile=", "globalknownhostsfile="} {
		if strings.HasPrefix(opt, name) {
			return true
		}
	}
	return false
}

// sshfsHint maps a failure message to an actionable hint, matching specific
// causes: a duplicate mount names fusermount3 without it being a config issue.
func sshfsHint(msg string) string {
	return sshfsHintForOS(runtime.GOOS, msg)
}

func sshfsHintForOS(goos, msg string) string {
	if goos == "darwin" {
		switch {
		case strings.Contains(msg, "Operation not permitted"), strings.Contains(msg, "macFUSE"), strings.Contains(msg, "macfuse"):
			return "Hint: macFUSE could not mount the filesystem. Check its approval in System Settings > Privacy & Security and confirm the installed SSHFS version supports your macFUSE version."
		case strings.Contains(msg, "sshfs: not found"), strings.Contains(msg, "executable file not found"):
			return "Hint: install a macFUSE-compatible SSHFS package and macFUSE."
		default:
			return ""
		}
	}
	switch {
	case strings.Contains(msg, "Operation not permitted"),
		strings.Contains(msg, "user_allow_other"),
		strings.Contains(msg, "Permission denied"):
		return "Hint: FUSE requires user_allow_other in /etc/fuse.conf.\nRun: sudo sed -i 's/^#user_allow_other/user_allow_other/' /etc/fuse.conf"
	case strings.Contains(msg, "sshfs: not found"),
		strings.Contains(msg, "executable file not found"):
		return "Hint: sshfs is not installed.\nInstall: sudo apt install sshfs  (or the equivalent for your distro)"
	default:
		return ""
	}
}

func (p *SftpPlugin) mountWithBodyNamed(ctx context.Context, dev device.Peer, body SftpBody, volumePath string, readOnly bool) (string, error) {
	if dev == nil {
		return "", errors.New("sftp: missing device")
	}
	if dev.State() != device.StatePaired {
		return "", errors.New("sftp: refusing to mount for an unpaired device")
	}
	// A fast disconnect/reconnect can overlap the previous mount's release.
	// Mount only after it settles, or report clearly instead of mounting into
	// a path the old unmount is about to remove.
	waitCtx, waitCancel := context.WithTimeout(ctx, disconnectCleanupBudget)
	err := p.waitForUnmount(waitCtx, dev.ID())
	waitCancel()
	if err != nil {
		return "", err
	}
	backend, err := sftpBackendForOS(p.cfg.Backend, runtime.GOOS)
	if err != nil {
		return "", err
	}
	// Coalesce overlapping mounts for this device. Without it, two mount
	// requests each create a session/server and the second registration
	// orphans the first.
	deviceID := dev.ID()
	return p.mountOnce(ctx, deviceID, func() (string, error) {
		// Detach from the first caller's context: every coalesced waiter
		// shares this attempt, so one caller's cancellation must not abort
		// the mount (or the other waiters) mid-flight — mountRunBudget is
		// the attempt's only deadline, mirroring beginUnmount.
		mountCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mountRunBudget)
		defer cancel()
		if backend == "native" {
			return p.mountNativeDarwin(mountCtx, dev, body, volumePath, readOnly)
		}
		return p.mountWithSSHFS(mountCtx, deviceID, body, volumePath, readOnly)
	})
}

func sftpBackendForOS(configured, goos string) (string, error) {
	if configured == "" || configured == "auto" {
		if goos == "darwin" {
			return "native", nil
		}
		return "sshfs", nil
	}
	switch configured {
	case "native":
		if goos != "darwin" {
			return "", fmt.Errorf("sftp: native backend is only available on macOS")
		}
	case "sshfs":
	case "auto":
	default:
		return "", fmt.Errorf("sftp: invalid backend %q", configured)
	}
	return configured, nil
}

func (p *SftpPlugin) mountWithSSHFS(ctx context.Context, deviceID string, body SftpBody, volumePath string, readOnly bool) (string, error) {
	mountPoint := p.mountPointFor(deviceID)
	if mountPoint == "" {
		return "", fmt.Errorf("sftp: device ID produces an unsafe mount path")
	}
	// Warn before the reuse check too: an existing mount at a hazardous spot
	// still needs telling, once per location.
	p.warnIfInBulkDeletableDir(mountPoint)

	// Idempotent: re-running sshfs onto a live mountpoint fails misleadingly,
	// so return the existing mount point (also a cheap file-manager reopen).
	if existing := p.MountedPath(deviceID); existing != "" {
		p.logger.Info("SFTP already mounted, reusing mount point",
			log.String("device_id", deviceID),
			log.String("mount_point", existing),
		)
		// Mounting is idempotent, so a mode flag can't apply to an existing
		// mount: report what it actually is instead of pretending.
		if existingRO := p.mountIsReadOnly(deviceID); existingRO != readOnly {
			p.logger.Info("read-only mode differs from the existing mount and cannot be changed in place; unmount first",
				log.String("device_id", deviceID),
				log.Bool("existing_read_only", existingRO),
				log.Bool("requested_read_only", readOnly),
			)
		}
		p.autoOpen(existing)
		return existing, nil
	}

	// Verify (or enroll) the phone's SSH host key before sshfs sees the
	// password: sshfs itself would otherwise trust whoever answers.
	knownHostsPath, err := p.prepareSSHFSHostKey(ctx, deviceID, body)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(mountPoint, 0700); err != nil {
		return "", fmt.Errorf("create mount point %s: %w", mountPoint, err)
	}

	// Prefer a reported storage volume. Older peers may expose only the
	// filesystem root, in which case it is the sole usable source despite its
	// permission-denied entries.
	remotePath := volumePath
	if remotePath == "" {
		if len(body.MultiPaths) > 0 {
			remotePath = body.MultiPaths[0]
		} else {
			remotePath = body.Path
		}
	}
	args, err := buildSSHFSArgs(body, remotePath, mountPoint, knownHostsPath, os.Getuid(), os.Getgid(), p.cfg.KeepaliveIntervalSecs, p.cfg.KeepaliveCount, p.cfg.ExtraSshfsOpts, readOnly)
	if err != nil {
		_ = os.Remove(mountPoint)
		return "", err
	}

	runner := p.runSSHFS
	if runner == nil {
		runner = p.defaultRunSSHFS
	}
	if err := runner(ctx, args, body.Password, mountPoint, deviceID); err != nil {
		_ = os.Remove(mountPoint)
		return "", err
	}

	// The mount point now IS the storage volume root, so the user browses
	// directly to the mount point — no extra navigation needed.
	browsePath := mountPoint

	// Track the mount point so Unmount() can call fusermount, and its mode so a
	// later --ro request against this mount can report the truth.
	p.mu.Lock()
	p.mountPoints[deviceID] = mountPoint
	p.mountReadOnly[deviceID] = readOnly
	p.mu.Unlock()

	if pid, err := findSSHFSPID(mountPoint); err == nil {
		p.mu.Lock()
		p.mountPIDs[deviceID] = pid
		p.mu.Unlock()
		p.logger.Debug("tracking sshfs PID", log.Int("pid", pid))
	} else {
		p.logger.Debug("could not find sshfs PID", log.Error(err))
	}

	p.logger.Info("SFTP mounted",
		log.String("mount_point", mountPoint),
		log.String("browse_path", browsePath),
	)
	p.publishMounted(deviceID, mountPoint, volumePath)

	p.autoOpen(browsePath)

	return browsePath, nil
}

// publishMounted announces a completed mount so clients can render a truthful
// mount toggle without inspecting /proc themselves.
func (p *SftpPlugin) publishMounted(deviceID, mountPoint, volumePath string) {
	if p.bus == nil {
		return
	}
	payload := map[string]any{"mountPoint": mountPoint}
	if volumePath != "" {
		payload["volume"] = volumePath
	}
	p.bus.Publish(events.TypeSftpMounted, deviceID, payload)
}

func (p *SftpPlugin) publishUnmounted(deviceID, mountPoint string) {
	if p.bus == nil {
		return
	}
	p.bus.Publish(events.TypeSftpUnmounted, deviceID, map[string]any{"mountPoint": mountPoint})
}

// autoOpen opens a browse path in the file manager, best effort, in a
// goroutine: a hung manager must never block the mount path.
func (p *SftpPlugin) autoOpen(browsePath string) {
	if !p.cfg.AutoOpen {
		return
	}
	cmd := p.cfg.OpenCommand
	if cmd == "" {
		cmd = defaultOpenCommand()
	}
	go func() {
		// StartDetached escapes the daemon's service cgroup on systemd
		// hosts: a file manager is far heavier than the daemon's
		// TasksMax/MemoryMax budget allows for.
		if err := sysexec.StartDetached(context.Background(), cmd, browsePath); err != nil {
			p.logger.Debug("auto-open failed", log.String("command", cmd), log.Error(err))
		}
	}()
}

func defaultOpenCommand() string {
	return defaultOpenCommandFor(runtime.GOOS)
}

func defaultOpenCommandFor(goos string) string {
	if goos == "darwin" {
		return "open"
	}
	return "xdg-open"
}

func (p *SftpPlugin) mountIsReadOnly(deviceID string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.mountReadOnly[deviceID]
}

// sshfsCommand builds the sshfs invocation. The mount context is canceled
// by callers as soon as the mount appears (mountWithBodyNamed defers
// cancel), so it must not kill sshfs: the FUSE daemon outlives the mount
// request. exec.CommandContext's default Cancel would SIGKILL sshfs right
// after a successful mount, leaving a stale kernel mount whose reads fail
// with ECONNREFUSED. The timeout paths in defaultRunSSHFS kill explicitly.
func sshfsCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "sshfs", args...)
	cmd.Cancel = func() error { return nil }
	return cmd
}

// defaultRunSSHFS invokes sshfs using a file for stderr to avoid pipe hangs
// on daemonization, and polls the kernel mount table until the mount appears.
func (p *SftpPlugin) defaultRunSSHFS(ctx context.Context, args []string, password, mountPoint, deviceID string) error {
	// A temporary file avoids os/exec pipe readers hanging indefinitely for
	// EOF on inherited descriptors when sshfs forks a background daemon.
	stderrFile, err := os.CreateTemp("", "kcd-sshfs-stderr-*")
	if err != nil {
		return fmt.Errorf("create stderr temp file: %w", err)
	}
	defer func() {
		_ = stderrFile.Close()
		_ = os.Remove(stderrFile.Name())
	}()

	cmd := sshfsCommand(ctx, args...)
	cmd.Stdin = strings.NewReader(password + "\n")
	cmd.Stdout = nil        // Discard into /dev/null so no stdout pipe is inherited.
	cmd.Stderr = stderrFile // Direct OS file descriptor bypasses io.Copy pipe goroutines.

	if err := cmd.Start(); err != nil {
		msg := readStderrFile(stderrFile)
		return formatSSHFSError(err, msg)
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	// sshfs mounts and forks within hundreds of milliseconds; bound kernel
	// polling to 5s so a wedged connection fails cleanly before client timeouts.
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	mountTimeout := time.After(5 * time.Second)
	reaped := false

	for {
		if mountExists(mountPoint) {
			return nil
		}
		select {
		case err := <-waitDone:
			reaped = true
			if err != nil {
				msg := readStderrFile(stderrFile)
				p.logger.Warn("sshfs failed",
					log.String("device_id", deviceID),
					log.String("mount_point", mountPoint),
					log.Error(err),
					log.String("stderr", msg),
				)
				return formatSSHFSError(err, msg)
			}
			// Exit code 0 means parent daemonized cleanly; keep polling mountExists.
		case <-mountTimeout:
			if !reaped && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			msg := readStderrFile(stderrFile)
			p.logger.Warn("sshfs mount timed out",
				log.String("device_id", deviceID),
				log.String("mount_point", mountPoint),
				log.String("stderr", msg),
			)
			return formatSSHFSError(fmt.Errorf("timed out waiting for mount to appear in kernel"), msg)
		case <-ctx.Done():
			if !reaped && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			msg := readStderrFile(stderrFile)
			return formatSSHFSError(ctx.Err(), msg)
		case <-ticker.C:
		}
	}
}

func readStderrFile(f *os.File) string {
	_, _ = f.Seek(0, 0)
	data, _ := io.ReadAll(f)
	return strings.TrimSpace(string(data))
}

func formatSSHFSError(err error, msg string) error {
	errMsg := fmt.Sprintf("sshfs failed: %v", err)
	if msg != "" {
		errMsg += "\n" + msg
	}
	if hint := sshfsHint(errMsg); hint != "" {
		errMsg += "\n\n" + hint
	}
	return fmt.Errorf("%s", errMsg)
}
