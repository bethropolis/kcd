package notification

import (
	"context"
	"fmt"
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

// maxConcurrentIconDownloads bounds parallel icon receives, matching the
// share/art receive caps elsewhere.
const maxConcurrentIconDownloads = 2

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
	// Bound concurrent downloads like share/art receives: notifications
	// are peer-paced, so an unbounded goroutine per icon packet would let
	// a flooding phone stack transfers without limit. The semaphore is
	// lazily created for struct-literal plugins in tests.
	p.mu.Lock()
	if p.iconSem == nil {
		p.iconSem = make(chan struct{}, maxConcurrentIconDownloads)
	}
	sem := p.iconSem
	p.mu.Unlock()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	default:
		p.logger.Debug("notification: icon download skipped, too many concurrent downloads")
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
	evicted := ""
	if _, exists := p.iconPaths[key]; !exists && len(p.iconPaths) >= maxTrackedNotifications {
		for otherKey, otherPath := range p.iconPaths {
			if otherKey != key {
				evicted = otherPath
				delete(p.iconPaths, otherKey)
				break
			}
		}
	}
	p.iconPaths[key] = path
	p.mu.Unlock()
	if evicted != "" {
		_ = os.Remove(evicted)
	}
}
func (p *NotificationPlugin) forgetIcon(key string) {
	p.mu.Lock()
	path := p.iconPaths[key]
	delete(p.iconPaths, key)
	p.mu.Unlock()
	if path != "" {
		_ = os.Remove(path)
	}
}
