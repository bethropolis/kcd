package notification

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bethropolis/kcd/internal/log"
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

// iconCachePath returns the validated cache path for a notification icon.
// The path is derived only from sanitized notification fields, never used
// directly from the phone.
func (p *NotificationPlugin) iconCachePath(appName, notifID, payloadHash string) (string, bool) {
	if p.iconDir == "" {
		return "", false
	}

	// Use the notification ID as the filename, restricted to safe chars:
	// ../ in a phone-supplied ID would otherwise escape the icon dir.
	safeName := nonAlphaNumeric.ReplaceAllString(appName, "_")
	safeID := sanitizeNotifID(notifID)
	cacheName := fmt.Sprintf("%s-%s", safeName, safeID)
	if payloadHash != "" {
		if !payloadHashPattern.MatchString(payloadHash) {
			return "", false
		}
		cacheName = strings.ToLower(payloadHash)
	}
	iconPath := filepath.Join(p.iconDir, cacheName+".png")

	// Belt and braces: confine the result to the icon dir even if the
	// sanitizer above ever regresses.
	if rel, err := filepath.Rel(p.iconDir, iconPath); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		p.logger.Warn("notification: icon path escapes cache dir, refusing",
			log.String("id", notifID))
		return "", false
	}
	return iconPath, true
}

// fetchIcon downloads the notification icon payload and returns the path to the
// saved file, or an empty string if unavailable.
func (p *NotificationPlugin) fetchIcon(
	ctx context.Context,
	deviceID, appName, notifID string,
	remoteIP net.IP,
	port int,
	size int64,
	hasIcon bool,
	expectedFP string,
	payloadHash ...string,
) string {
	if !p.cfg.FetchIcons || p.tlsConfig == nil || p.iconDir == "" {
		// Fall back to icon name derived from app name.
		return ""
	}

	hash := ""
	if len(payloadHash) > 0 {
		hash = payloadHash[0]
	}
	iconPath, ok := p.iconCachePath(appName, notifID, hash)
	if !ok {
		p.logger.Debug("notification: no valid icon cache path",
			log.String("device_id", deviceID),
			log.Bool("has_payload_hash", hash != ""),
		)
		return ""
	}

	key := p.notifKey(deviceID, notifID)
	// Android sends icon bytes only when the hash changes; a matching cached
	// file can be reused when the packet carries metadata without a payload.
	if !hasIcon {
		if fileUsable(iconPath) {
			p.rememberIcon(key, iconPath)
			return iconPath
		}
		// Older Android builds omit payloadHash on update packets. The icon
		// downloaded for this notification identity is still the correct one.
		p.mu.RLock()
		previous := p.iconPaths[key]
		p.mu.RUnlock()
		if fileUsable(previous) {
			p.rememberIcon(key, previous)
			return previous
		}
		p.forgetIcon(key)
		p.logger.Debug("notification: no icon payload or cached icon",
			log.String("device_id", deviceID),
			log.Bool("has_payload_hash", hash != ""),
		)
		return ""
	}
	if size <= 0 || size > 1024*1024 {
		p.logger.Debug("notification: icon payload size out of range",
			log.String("device_id", deviceID),
			log.Int64("payload_size", size),
		)
		return ""
	}

	if _, err := transport.ReceiveToFile(ctx, remoteIP, port, size, iconPath, p.tlsConfig, expectedFP, p.logger, transport.ReceiveOptions{MaxSize: 1024 * 1024, Sidechannel: p.sidechannel}); err != nil {
		p.logger.Debug("notification: icon download failed",
			log.String("device_id", deviceID),
			log.Error(err),
		)
		return ""
	}
	p.rememberIcon(key, iconPath)
	return iconPath
}

func fileUsable(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= 1024*1024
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
