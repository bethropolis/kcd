package notification

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/desktop/notify"
)

// closeNotification closes a previously-shown desktop popup by id.
func (p *NotificationPlugin) closeNotification(desktopID string) {
	if p.goos == "darwin" {
		return
	}
	go func() {
		_ = p.newExec(context.Background(), "gdbus", "call", "--session",
			"--dest", "org.freedesktop.Notifications",
			"--object-path", "/org/freedesktop/Notifications",
			"--method", "org.freedesktop.Notifications.CloseNotification",
			desktopID,
		).Run()
	}()
}

// sendDesktopNotification calls notify-send with the collected parameters.
func (p *NotificationPlugin) sendDesktopNotification(devID, appName, id, title, text, iconPath string) {
	backend := p.backend
	if backend == "" || backend == "auto" {
		backend = notificationBackend(p.goos)
	}
	if backend == "none" {
		return
	}
	// Stack same-app notifications so they replace instead of flooding; daemons
	// ignoring the hint are covered by --replace-id below.
	groupHint := "string:x-dunst-stack-tag:kcd-" + appName

	args := []string{"-a", appName}
	if p.cfg.Urgency != "" {
		args = append(args, "-u", p.cfg.Urgency)
	}
	if p.cfg.ExpireMS >= 0 {
		args = append(args, "-t", strconv.Itoa(p.cfg.ExpireMS))
	}

	// No icon by default: pass explicit empty so daemons don't derive one
	// from the app name and render a placeholder. show_icons uses the download.
	iconArg := ""
	if p.cfg.ShowIcons {
		iconArg = strings.ToLower(strings.ReplaceAll(appName, " ", "-"))
		if iconPath != "" {
			iconArg = iconPath
		}
		if iconArg == "" {
			iconArg = "smartphone"
		}
	}
	if backend == "osascript" {
		command, args := notify.Command("darwin", notify.Message{Title: title, Body: text})
		_, _ = p.newExec(context.Background(), command, args...).Output()
		return
	}
	args = append(args, "-i", iconArg, "-h", groupHint)

	if p.canCloseNotifs && id != "" {
		// Android re-posts each update under a stable id; replaces_id keeps
		// them one popup. `replace_notifications = false` disables this.
		if p.cfg.ReplaceNotifications {
			key := p.notifKey(devID, id)
			// Cancel-grace: if a cancel was deferred for this key, drop it so
			// the popup is updated in place rather than closed and re-opened.
			if t, ok := p.pendingCloses.LoadAndDelete(key); ok {
				t.(*time.Timer).Stop()
			}
			if prevID, ok := p.notifIDs.Load(key); ok {
				if s, ok := prevID.(string); ok && s != "" {
					args = append(args, "-r", s)
				}
			}
		}
		// "--" ends option parsing so a phone title/body starting with '-'
		// isn't misparsed as a notify-send flag.
		args = append(args, "--print-id", "--", title, text)
	} else {
		args = append(args, "--", title, text)
	}

	command := "notify-send"
	if backend == "dbus" {
		args = []string{"call", "--session", "--dest", "org.freedesktop.Notifications", "--object-path", "/org/freedesktop/Notifications", "--method", "org.freedesktop.Notifications.Notify", appName, "0", iconArg, title, text, "[]", "{}", "-1"}
		command = "gdbus"
	}
	out, err := p.newExec(context.Background(), command, args...).Output()
	if err == nil && p.canCloseNotifs && id != "" {
		if desktopID := strings.TrimSpace(string(out)); desktopID != "" {
			p.notifIDs.Store(p.notifKey(devID, id), desktopID)
		}
	}
}

func notificationBackend(goos string) string {
	if goos == "darwin" {
		return "osascript"
	}
	return "notify-send"
}
