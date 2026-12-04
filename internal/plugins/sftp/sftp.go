package sftp

import (
	"runtime"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
)

var _ plugin.Plugin = (*SftpPlugin)(nil)

func NewSftpPlugin(cfg config.SFTPConfig, bus *events.Bus, logger log.Logger) *SftpPlugin {
	p := &SftpPlugin{
		cfg:           cfg,
		bus:           bus,
		logger:        logger.With(log.String("plugin", "sftp")),
		lastBody:      make(map[string]SftpBody),
		deviceNames:   make(map[string]string),
		pending:       make(map[string]chan sftpResult),
		mountPoints:   make(map[string]string),
		mountReadOnly: make(map[string]bool),
		mountPIDs:     make(map[string]int),
		nativeMounts:  make(map[string]*nativeMount),
	}
	p.runSSHFS = p.defaultRunSSHFS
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
	// Via MountedPath, so a mount adopted from the kernel is cleaned up too
	// rather than surviving every disconnect untouched. A native mount left
	// by a previous daemon session has no live session but is still released
	// through nativeMountCandidate.
	if p.MountedPath(deviceID) != "" || p.nativeMountCandidate(deviceID) != "" {
		p.logger.Info("device disconnected, cleaning up SFTP mount",
			log.String("device_id", deviceID),
		)
		if err := p.Unmount(deviceID); err != nil {
			p.logger.Warn("failed to unmount on disconnect",
				log.String("device_id", deviceID),
				log.Error(err),
			)
		}
	}

	// Evict cached credentials to prevent slow memory leak.
	p.mu.Lock()
	delete(p.lastBody, deviceID)
	p.mu.Unlock()
}
