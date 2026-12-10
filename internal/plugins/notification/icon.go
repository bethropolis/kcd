package notification

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

var notifIDChars = regexp.MustCompile(`[^a-zA-Z0-9._-]`)
var payloadHashPattern = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)

func sanitizeNotifID(id string) string {
	if safe := notifIDChars.ReplaceAllString(id, "_"); safe != "" {
		return safe
	}
	return "default"
}

func (p *NotificationPlugin) notifKey(devID, id string) string { return devID + "|" + id }

func (p *NotificationPlugin) iconCachePath(appName, notifID, payloadHash string) (string, bool) {
	p.mu.RLock()
	iconDir := p.iconDir
	p.mu.RUnlock()
	if iconDir == "" {
		return "", false
	}
	cacheName := fmt.Sprintf("%s-%s", nonAlphaNumeric.ReplaceAllString(appName, "_"), sanitizeNotifID(notifID))
	if payloadHash != "" {
		if !payloadHashPattern.MatchString(payloadHash) {
			return "", false
		}
		cacheName = strings.ToLower(payloadHash)
	}
	path := filepath.Join(iconDir, cacheName+".png")
	rel, err := filepath.Rel(iconDir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return path, true
}

func (p *NotificationPlugin) iconPath(appName, notifID string, payloadHash ...string) string {
	if !p.cfg.FetchIcons {
		return ""
	}
	hash := ""
	if len(payloadHash) > 0 {
		hash = payloadHash[0]
	}
	path, ok := p.iconCachePath(appName, notifID, hash)
	if !ok {
		return ""
	}
	return path
}

func (p *NotificationPlugin) cachedIcon(appName, notifID string, payloadHash ...string) string {
	path := p.iconPath(appName, notifID, payloadHash...)
	if fileUsable(path) {
		return path
	}
	return ""
}

func (p *NotificationPlugin) fetchIcon(ctx context.Context, deviceID, appName, notifID string, remoteIP net.IP, port int, size int64, hasIcon bool, expectedFP string, payloadHash ...string) string {
	path := p.iconPath(appName, notifID, payloadHash...)
	key := p.notifKey(deviceID, notifID)
	if path == "" {
		return ""
	}
	if !hasIcon {
		if fileUsable(path) {
			p.rememberIcon(key, path)
			return path
		}
		p.mu.RLock()
		previous := p.iconPaths[key]
		p.mu.RUnlock()
		if fileUsable(previous) {
			return previous
		}
		return ""
	}
	if p.tlsConfig == nil || remoteIP == nil || size <= 0 || size > 1024*1024 {
		return ""
	}
	if _, err := transport.ReceiveToFile(ctx, remoteIP, port, size, path, p.tlsConfig, expectedFP, p.logger, transport.ReceiveOptions{MaxSize: 1024 * 1024, Sidechannel: p.sidechannel}); err != nil {
		p.logger.Debug("notification: icon download failed", log.String("device_id", deviceID), log.Error(err))
		return ""
	}
	p.rememberIcon(key, path)
	return path
}

func (p *NotificationPlugin) fetchIconFor(ctx context.Context, dev device.Peer, appName, notifID string, info protocol.TransferInfo, size int64, hasIcon bool, payloadHash ...string) string {
	path := p.iconPath(appName, notifID, payloadHash...)
	key := p.notifKey(dev.ID(), notifID)
	if path == "" {
		return ""
	}
	if !hasIcon {
		if cached := p.cachedIcon(appName, notifID, payloadHash...); cached != "" {
			p.rememberIcon(key, cached)
			return cached
		}
		p.mu.RLock()
		previous := p.iconPaths[key]
		p.mu.RUnlock()
		if fileUsable(previous) {
			return previous
		}
		return ""
	}
	if size <= 0 || size > 1024*1024 {
		return ""
	}
	if peer, ok := device.AsPayloadPeer(dev); ok {
		if _, err := peer.ReceivePayload(ctx, &info, size, path, transport.ReceiveOptions{MaxSize: 1024 * 1024, Sidechannel: p.sidechannel}); err != nil {
			p.logger.Debug("notification: icon download failed", log.Error(err))
			return ""
		}
		p.rememberIcon(key, path)
		return path
	}
	remoteIP := dev.RemoteIP()
	if p.tlsConfig == nil || remoteIP == nil {
		return ""
	}
	if _, err := transport.ReceiveToFile(ctx, remoteIP, info.Port, size, path, p.tlsConfig, cert.PinnedFingerprint(dev.PeerCert()), p.logger, transport.ReceiveOptions{MaxSize: 1024 * 1024, Sidechannel: p.sidechannel}); err != nil {
		p.logger.Debug("notification: icon download failed", log.Error(err))
		return ""
	}
	p.rememberIcon(key, path)
	return path
}

func fileUsable(path string) bool {
	if path == "" {
		return false
	}
	i, e := os.Stat(path)
	return e == nil && i.Mode().IsRegular() && i.Size() > 0 && i.Size() <= 1024*1024
}
func (p *NotificationPlugin) rememberIcon(key, path string) {
	p.mu.Lock()
	if p.iconPaths == nil {
		p.iconPaths = make(map[string]string)
	}
	p.iconPaths[key] = path
	p.mu.Unlock()
}
func (p *NotificationPlugin) forgetIcon(key string) {
	p.mu.Lock()
	delete(p.iconPaths, key)
	p.mu.Unlock()
}
