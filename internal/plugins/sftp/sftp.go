package sftp

import (
	"context"
	"runtime"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
)

// disconnectCleanupBudget bounds how long the background release may run. The
// disconnect itself has already been reported; a mount that cannot be released
// inside this window is left for a later mount attempt or shutdown.
const disconnectCleanupBudget = 15 * time.Second

// mountRunBudget bounds one coalesced mount attempt. The attempt runs on a
// context detached from every caller (mirroring unmount releases), so this
// is its only deadline.
const mountRunBudget = 2 * time.Minute

var _ plugin.Plugin = (*SftpPlugin)(nil)

func NewSftpPlugin(cfg config.SFTPConfig, bus *events.Bus, logger log.Logger) *SftpPlugin {
	p := &SftpPlugin{
		cfg:               cfg,
		bus:               bus,
		logger:            logger.With(log.String("plugin", "sftp")),
		lastBody:          make(map[string]SftpBody),
		pending:           make(map[string]chan sftpResult),
		mountPoints:       make(map[string]string),
		mountReadOnly:     make(map[string]bool),
		mountPIDs:         make(map[string]int),
		deviceNames:       make(map[string]string),
		nativeMounts:      make(map[string]*nativeMount),
		unmounts:          make(map[string]*unmountCall),
		bluetoothNotified: make(map[string]bool),
	}
	p.runSSHFS = p.defaultRunSSHFS
	p.sshAuthenticate = p.authenticateSSHHostKey
	return p
}

func (p *SftpPlugin) Name() string            { return "SFTP" }
func (p *SftpPlugin) Timeout() time.Duration  { return 5 * time.Second }
func (p *SftpPlugin) IncomingTypes() []string { return []string{"kdeconnect.sftp"} }
func (p *SftpPlugin) OutgoingTypes() []string { return []string{"kdeconnect.sftp.request"} }

func (p *SftpPlugin) OnConnect(dev device.Peer) {
	p.mu.Lock()
	p.deviceNames[dev.ID()] = dev.Name()
	_, live := p.nativeMounts[dev.ID()]
	p.mu.Unlock()

	// A native mount is served by this process; after a restart the kernel
	// may still show one while its WebDAV session is gone. Report the truth
	// instead of pretending the old mount resumed.
	if runtime.GOOS == "darwin" && !live {
		if candidate := p.nativeMountCandidate(dev.ID()); candidate != "" {
			p.logger.Warn("sftp: native mount from a previous daemon session is still mounted but not live; request fresh credentials to remount, or release it manually",
				log.String("device_id", dev.ID()),
				log.String("mount_point", candidate),
			)
		}
	}
}

func (p *SftpPlugin) OnDisconnect(dev device.Peer) {
	deviceID := dev.ID()

	// Evict cached credentials immediately; cleanup must not extend their
	// lifetime past the connection.
	p.mu.Lock()
	delete(p.lastBody, deviceID)
	delete(p.bluetoothNotified, deviceID)
	p.mu.Unlock()

	// Via MountedPath, so a mount adopted from the kernel is cleaned up too
	// rather than surviving every disconnect untouched. A native mount left
	// by a previous daemon session has no live session but is still released
	// through nativeMountCandidate.
	p.mu.RLock()
	_, liveNative := p.nativeMounts[deviceID]
	p.mu.RUnlock()
	mountPoint := p.MountedPath(deviceID)
	candidate := p.nativeMountCandidate(deviceID)
	needUnmount := mountPoint != "" || candidate != ""
	if !liveNative && !needUnmount {
		return
	}

	// Resolving the path is cheap (Getfsstat with MNT_NOWAIT); releasing it is
	// not. A wedged network or FUSE mount can block umount indefinitely, and
	// this callback runs on the disconnect path before device.disconnected is
	// published. Start the release and return so the bar learns the device is
	// gone even when an unmount never completes.
	p.logger.Info("device disconnected, cleaning up SFTP mount",
		log.String("device_id", deviceID),
	)
	if !needUnmount {
		// A native session can exist while its mount is still being
		// established. It still must not survive the disconnect, or its
		// reconnect loop could revive the volume later.
		go p.stopNativeMount(deviceID)
		return
	}
	// Register the release synchronously so an immediate reconnect cannot
	// start a new mount before cleanup is visible in waitForUnmount.
	call := p.beginUnmount(deviceID)
	go func() {
		// unmountNow stops the process-owned WebDAV/SSH session before
		// releasing the kernel entry. Left alive, its reconnect loop would
		// revive the mount when the phone returns, which is exactly the
		// automatic remount the user does not want.
		ctx, cancel := context.WithTimeout(context.Background(), disconnectCleanupBudget)
		defer cancel()
		select {
		case <-call.done:
			if call.err != nil {
				p.logger.Warn("failed to unmount on disconnect",
					log.String("device_id", deviceID),
					log.Error(call.err),
				)
			}
		case <-ctx.Done():
			p.logger.Warn("timed out unmounting SFTP on disconnect",
				log.String("device_id", deviceID),
				log.Error(ctx.Err()),
			)
		}
	}()
}
