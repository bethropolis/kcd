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

// notifIDChars restricts phone-provided notification IDs to filename-safe
// characters when they're embedded in icon cache paths.
var notifIDChars = regexp.MustCompile(`[^a-zA-Z0-9._-]`)
var payloadHashPattern = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)

// sanitizeNotifID strips everything but safe chars so IDs can't escape the
// icon cache via separators; empty results fall back to "default".
func sanitizeNotifID(id string) string {
	if safe := notifIDChars.ReplaceAllString(id, "_"); safe != "" {
		return safe
	}
	return "default"
}

// notifKey scopes a notification id to its device so two paired phones with
// colliding Android notification keys don't replace each other's popups.
func (p *NotificationPlugin) notifKey(devID, id string) string {
	return devID + "|" + id
}

// iconPath resolves the cache path for an icon, or "" when icon caching is
// unavailable or the derived name escapes the cache directory.
func (p *NotificationPlugin) iconPath(appName, notifID string, payloadHash ...string) string {
	if !p.cfg.FetchIcons || p.iconDir == "" {
		return ""
	}
	safeName := nonAlphaNumeric.ReplaceAllString(appName, "_")
	safeID := sanitizeNotifID(notifID)
	cacheName := fmt.Sprintf("%s-%s", safeName, safeID)
	if len(payloadHash) > 0 && payloadHash[0] != "" {
		if !payloadHashPattern.MatchString(payloadHash[0]) {
			return ""
		}
		cacheName = strings.ToLower(payloadHash[0])
	}
	iconPath := filepath.Join(p.iconDir, cacheName+".png")

	// Belt and braces: confine the result to the icon dir even if the
	// sanitizer above ever regresses.
	if rel, err := filepath.Rel(p.iconDir, iconPath); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		p.logger.Warn("notification: icon path escapes cache dir, refusing",
			log.String("id", notifID))
		return ""
	}
	return iconPath
}

// cachedIcon returns an existing cached icon, or "" when none is available.
func (p *NotificationPlugin) cachedIcon(appName, notifID string, payloadHash ...string) string {
	iconPath := p.iconPath(appName, notifID, payloadHash...)
	if iconPath == "" {
		return ""
	}
	if _, err := os.Stat(iconPath); err == nil {
		return iconPath
	}
	return ""
}

// fetchIconFor downloads an icon through the device's transport-neutral
// payload link, falling back to the LAN side-channel for legacy peers.
func (p *NotificationPlugin) fetchIconFor(
	ctx context.Context,
	dev device.Peer,
	appName, notifID string,
	info protocol.TransferInfo,
	size int64,
	hasIcon bool,
	payloadHash ...string,
) string {
	iconPath := p.iconPath(appName, notifID, payloadHash...)
	if iconPath == "" {
		return ""
	}
	if !hasIcon {
		return p.cachedIcon(appName, notifID, payloadHash...)
	}
	if size <= 0 || size > 1024*1024 {
		return ""
	}

	if peer, ok := device.AsPayloadPeer(dev); ok {
		if _, err := peer.ReceivePayload(ctx, &info, size, iconPath, transport.ReceiveOptions{MaxSize: 1024 * 1024, Sidechannel: p.sidechannel}); err != nil {
			p.logger.Debug("notification: icon download failed", log.Error(err))
			return ""
		}
		return iconPath
	}

	remoteIP := dev.RemoteIP()
	if p.tlsConfig == nil || remoteIP == nil {
		return ""
	}
	if _, err := transport.ReceiveToFile(ctx, remoteIP, info.Port, size, iconPath, p.tlsConfig, cert.PinnedFingerprint(dev.PeerCert()), p.logger, transport.ReceiveOptions{MaxSize: 1024 * 1024, Sidechannel: p.sidechannel}); err != nil {
		p.logger.Debug("notification: icon download failed", log.Error(err))
		return ""
	}
	return iconPath
}
