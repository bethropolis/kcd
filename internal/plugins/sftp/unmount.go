package sftp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/sysexec"
)

// unmountCall is one in-flight release shared by every caller for a device.
type unmountCall struct {
	done chan struct{}
	err  error
}

// mountCall is one in-flight mount shared by every caller for a device.
type mountCall struct {
	done chan struct{}
	path string
	err  error
}

// mountOnce runs start at most once per device at a time; concurrent callers
// share its result. The mount keeps running if a caller's context expires,
// mirroring unmount releases, so a mount is never abandoned mid-flight.
func (p *SftpPlugin) mountOnce(ctx context.Context, deviceID string, start func() (string, error)) (string, error) {
	call := p.beginMount(deviceID, start)
	select {
	case <-call.done:
		return call.path, call.err
	case <-ctx.Done():
		return "", fmt.Errorf("sftp: mount for device %s is still running: %w", deviceID, ctx.Err())
	}
}

// beginMount starts one mount per device, or returns the one already in
// flight. Concurrent mount requests must not each create a session and
// server whose registrations overwrite one another.
func (p *SftpPlugin) beginMount(deviceID string, start func() (string, error)) *mountCall {
	p.mu.Lock()
	if p.mounts == nil {
		p.mounts = make(map[string]*mountCall)
	}
	call := p.mounts[deviceID]
	if call == nil {
		call = &mountCall{done: make(chan struct{})}
		p.mounts[deviceID] = call
		go func() {
			call.path, call.err = start()
			close(call.done)
			p.mu.Lock()
			if p.mounts[deviceID] == call {
				delete(p.mounts, deviceID)
			}
			p.mu.Unlock()
		}()
	}
	p.mu.Unlock()
	return call
}

// Unmount releases a device mount and waits for completion.
func (p *SftpPlugin) Unmount(deviceID string) error {
	return p.UnmountContext(context.Background(), deviceID)
}

// UnmountContext releases a device mount, or returns when ctx expires while a
// wedged filesystem still holds the release. The release itself keeps running
// so a successful umount is never abandoned mid-flight.
func (p *SftpPlugin) UnmountContext(ctx context.Context, deviceID string) error {
	call := p.beginUnmount(deviceID)
	select {
	case <-call.done:
		return call.err
	case <-ctx.Done():
		return fmt.Errorf("sftp: unmount for device %s is still running: %w", deviceID, ctx.Err())
	}
}

// beginUnmount starts one release per device, or returns the one already in
// flight. Concurrent disconnect cleanup and a user retry must not race two
// umount processes against the same mount.
func (p *SftpPlugin) beginUnmount(deviceID string) *unmountCall {
	p.mu.Lock()
	if call := p.unmounts[deviceID]; call != nil {
		p.mu.Unlock()
		return call
	}
	call := &unmountCall{done: make(chan struct{})}
	p.unmounts[deviceID] = call
	p.mu.Unlock()

	go func() {
		call.err = p.unmountNow(deviceID)
		close(call.done)
		p.mu.Lock()
		if p.unmounts[deviceID] == call {
			delete(p.unmounts, deviceID)
		}
		p.mu.Unlock()
	}()
	return call
}

// waitForUnmount keeps a reconnect from mounting into a path that an earlier
// release still owns.
func (p *SftpPlugin) waitForUnmount(ctx context.Context, deviceID string) error {
	p.mu.RLock()
	call := p.unmounts[deviceID]
	p.mu.RUnlock()
	if call == nil {
		return nil
	}
	select {
	case <-call.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("sftp: previous mount release for device %s is still in progress: %w", deviceID, ctx.Err())
	}
}

func (p *SftpPlugin) unmountNow(deviceID string) error {
	// The native WebDAV mount is served by this process. Stop that session
	// before resolving the path so MountedPath cannot report a live-looking
	// kernel entry whose server is about to disappear.
	if runtime.GOOS == "darwin" {
		p.stopNativeMount(deviceID)
	}
	p.mu.RLock()
	_, hadCached := p.mountPoints[deviceID]
	p.mu.RUnlock()

	// Resolved, not read from the map: a pre-restart mount is absent from
	// cache but live, and "not mounted" would strand its sshfs process.
	mountPoint := p.MountedPath(deviceID)
	if mountPoint == "" {
		// A native mount can survive a daemon restart while its WebDAV
		// session cannot. Release it by path when the device name is known.
		if candidate := p.nativeMountCandidate(deviceID); candidate != "" {
			p.logger.Info("releasing stale native SFTP mount without a live session",
				log.String("device_id", deviceID),
				log.String("mount_point", candidate),
			)
			return p.unmountDarwin(deviceID, candidate)
		}
		if hadCached {
			// A stale cached mount was detected and cleared by MountedPath.
			return nil
		}
		// Nothing mounted, but a released mount may leave its directory: clear
		// it and report the asked-for state, not an error.
		leftover := p.mountPointFor(deviceID)
		if p.removeLeftoverDir(deviceID, leftover) {
			p.logger.Info("removed leftover SFTP mount directory",
				log.String("device_id", deviceID),
				log.String("mount_point", leftover),
			)
		}
		// A client can still hold a mounted flag from before a reconnect. The
		// asked-for end state is already true, so publish it even though the
		// CLI still gets the distinguishing error below.
		p.publishUnmounted(deviceID, leftover)
		return fmt.Errorf("not mounted: no SFTP mount for device %s", deviceID)
	}

	// The kernel is the source of truth: releasing an already-gone mount
	// fails forever, so erroring there would wedge the device as "mounted".
	if !mountExists(mountPoint) {
		p.logger.Info("SFTP mount already released, clearing stale state",
			log.String("device_id", deviceID),
			log.String("mount_point", mountPoint),
		)
		p.finishUnmount(deviceID, mountPoint)
		return nil
	}

	if runtime.GOOS == "darwin" {
		return p.unmountDarwin(deviceID, mountPoint)
	}
	p.mu.RLock()
	pid := p.mountPIDs[deviceID]
	p.mu.RUnlock()

	p.logger.Info("unmounting SFTP share", log.String("mount_point", mountPoint))

	// Graceful shutdown first (SIGTERM, wait, SIGKILL); kernel-adopted mounts
	// carry no tracked PID, so look one up instead of skipping the step.
	hasPID := pid != 0
	if !hasPID {
		if found, err := findSSHFSPID(mountPoint); err == nil {
			pid, hasPID = found, true
		}
	}
	if hasPID {
		p.logger.Debug("sending SIGTERM to sshfs", log.Int("pid", pid))
		proc, err := os.FindProcess(pid)
		if err == nil {
			if err := proc.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
				p.logger.Debug("sshfs SIGTERM failed", log.Int("pid", pid), log.Error(err))
			} else if waitProcessExit(pid, 3*time.Second) {
				p.logger.Debug("sshfs exited after SIGTERM")
			} else {
				p.logger.Debug("sshfs did not exit after SIGTERM, sending SIGKILL")
				_ = proc.Kill()
				waitProcessExit(pid, time.Second)
			}
		}
	}

	// Ensure the mount point is released (bounded: a wedged FUSE mount
	// must not hang Unmount forever).
	tool := "fusermount3"
	if _, err := exec.LookPath(tool); err != nil {
		tool = "fusermount"
	}
	unmountCtx, unmountCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer unmountCancel()
	out, err := sysexec.Run(unmountCtx, tool, "-u", mountPoint)
	if err == nil {
		p.finishUnmount(deviceID, mountPoint)
		return nil
	}

	detail := strings.TrimSpace(string(out))

	// It may have gone while we were killing the sshfs process.
	if !mountExists(mountPoint) {
		p.logger.Info("SFTP mount released during unmount",
			log.String("mount_point", mountPoint),
			log.String("output", detail),
		)
		p.finishUnmount(deviceID, mountPoint)
		return nil
	}

	// Still present but dead: a normal unmount refuses it ("Transport endpoint
	// is not connected"), so detach lazily — insiders see ENOTCONN, not a hang.
	if strings.Contains(detail, "Transport endpoint is not connected") {
		lazyOut, lazyErr := sysexec.Run(unmountCtx, tool, "-uz", mountPoint)
		if lazyErr == nil {
			p.logger.Info("SFTP mount force-detached with a lazy unmount",
				log.String("mount_point", mountPoint),
			)
			p.finishUnmount(deviceID, mountPoint)
			return nil
		}
		p.logger.Warn("lazy unmount failed",
			log.String("mount_point", mountPoint),
			log.Error(lazyErr),
			log.String("output", strings.TrimSpace(string(lazyOut))),
		)
		detail = detail + " (lazy unmount also failed: " + strings.TrimSpace(string(lazyOut)) + ")"
	}

	// Keep the tracked state: the mount is genuinely still there, and the
	// caller needs a retry to clear it.
	p.logger.Warn("fusermount failed",
		log.String("mount_point", mountPoint),
		log.Error(err),
		log.String("output", detail),
	)
	if detail != "" {
		detail = ": " + detail
	}
	return fmt.Errorf("stale SFTP mount at %s could not be released, %s failed: %v%s",
		mountPoint, tool, err, detail)
}

// UnmountIfMounted releases a device mount while treating an absent mount as success.
func (p *SftpPlugin) UnmountIfMounted(deviceID string) error {
	if p.MountedPath(deviceID) == "" && p.nativeMountCandidate(deviceID) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), disconnectCleanupBudget)
	defer cancel()
	return p.UnmountContext(ctx, deviceID)
}

// ForgetDevice drops local metadata associated with an unpaired phone. It
// also forgets the SSH host-key pin: an explicit unpair is the documented
// trust-reset path, and a failed mount must never reset it. A reset failure is
// returned so the unpair can report that trust was not actually revoked.
func (p *SftpPlugin) ForgetDevice(deviceID string) error {
	p.mu.Lock()
	delete(p.deviceNames, deviceID)
	delete(p.lastBody, deviceID)
	p.mu.Unlock()

	if err := p.hostKeyPins().reset(deviceID); err != nil {
		return fmt.Errorf("sftp: reset SSH host-key pin: %w", err)
	}
	if path, err := p.hostKeyPins().knownHostsPath(deviceID); err == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("sftp: remove sshfs known-hosts file: %w", err)
		}
	}
	return nil
}

// finishUnmount clears tracked state and removes the mount directory. Called
// once the mount is confirmed released.
func (p *SftpPlugin) finishUnmount(deviceID, mountPoint string) {
	p.stopNativeMount(deviceID)
	p.mu.Lock()
	delete(p.mountPoints, deviceID)
	delete(p.mountPIDs, deviceID)
	delete(p.mountReadOnly, deviceID)
	p.mu.Unlock()

	_ = os.Remove(mountPoint)
	p.logger.Info("SFTP unmounted", log.String("mount_point", mountPoint))
	p.publishUnmounted(deviceID, mountPoint)
}

// removeLeftoverDir removes a mount directory left behind by a mount that is
// no longer in the kernel, reporting whether there was one.
func (p *SftpPlugin) removeLeftoverDir(deviceID, mountPoint string) bool {
	if _, err := os.Stat(mountPoint); err != nil {
		return false
	}
	p.mu.Lock()
	delete(p.mountPoints, deviceID)
	delete(p.mountPIDs, deviceID)
	delete(p.mountReadOnly, deviceID)
	p.mu.Unlock()
	// Best effort: a non-empty or busy directory just stays, and the error
	// above still tells the caller nothing is mounted.
	return os.Remove(mountPoint) == nil
}

// UnmountAll releases every tracked mount, returning on completion or ctx
// expiry — which is not "unmounted"; sound only because shutdown is the caller.
func (p *SftpPlugin) UnmountAll(ctx context.Context) {
	// Shutdown unmounts explicitly (OnDisconnect skips graceful stops) and
	// concurrently: rm -rf would otherwise descend into a live mount.
	p.mu.RLock()
	ids := make([]string, 0, len(p.mountPoints))
	for id := range p.mountPoints {
		ids = append(ids, id)
	}
	p.mu.RUnlock()

	if len(ids) == 0 {
		return
	}
	p.logger.Info("releasing SFTP mounts on shutdown", log.Int("count", len(ids)))

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(deviceID string) {
			defer wg.Done()
			if err := p.Unmount(deviceID); err != nil {
				p.logger.Warn("could not release SFTP mount on shutdown",
					log.String("device_id", deviceID),
					log.Error(err),
				)
			}
		}(id)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		p.logger.Warn("timed out releasing SFTP mounts; some may survive this shutdown",
			log.Error(ctx.Err()),
		)
	}
}
