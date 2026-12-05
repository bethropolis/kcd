package notification

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/protocol"
)

// Handle processes an incoming notification.
func (p *NotificationPlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	var body NotificationBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return err
	}

	// Handle cancellation — close the corresponding desktop notification.
	if body.IsCancel {
		if body.ID != "" {
			key := p.notifKey(dev.ID(), body.ID)
			if desktopID, ok := p.notifIDs.Load(key); ok {
				if p.cfg.CancelGraceMS > 0 {
					// Hold the popup through the cancel grace so a same-id re-post
					// updates it in place; close when the window passes with none.
					if t, ok := p.pendingCloses.Load(key); ok {
						t.(*time.Timer).Stop()
					}
					want := desktopID.(string)
					p.pendingCloses.Store(key, time.AfterFunc(
						time.Duration(p.cfg.CancelGraceMS)*time.Millisecond,
						func() {
							if cur, ok := p.notifIDs.LoadAndDelete(key); ok {
								// Only close the popup we scheduled — if a
								// re-post replaced it, leave the new one.
								if cur.(string) == want {
									p.closeNotification(want)
								}
							}
							p.pendingCloses.Delete(key)
						},
					))
				} else {
					p.notifIDs.Delete(key)
					p.closeNotification(desktopID.(string))
				}
			}
		}
		p.forgetIcon(p.notifKey(dev.ID(), body.ID))
		if p.bus != nil {
			p.bus.Publish(events.TypeNotificationCanceled, dev.ID(), map[string]string{"id": body.ID})
		}
		return nil
	}

	// Skip non-clearable notifications (media playback, foreground services).
	if p.cfg.SkipNonClearable && !body.IsClearable {
		return nil
	}

	var publish func(iconPath string, iconUpdate bool)
	if p.bus != nil {
		payload := map[string]any{
			"id":      body.ID,
			"appName": body.AppName,
			"title":   body.Title,
			"text":    body.Text,
		}
		if body.Silent {
			payload["silent"] = true
		}
		if body.Ticker != "" {
			payload["ticker"] = body.Ticker
		}
		if body.Time != "" {
			payload["time"] = body.Time
		}
		if body.GroupName != "" {
			payload["groupName"] = body.GroupName
		}
		if len(body.Actions) > 0 {
			payload["actions"] = body.Actions
		}
		if len(body.Conversation) > 0 {
			payload["conversation"] = body.Conversation
		}
		if body.RequestReplyId != "" {
			payload["requestReplyId"] = body.RequestReplyId
		}
		if body.PayloadHash != "" {
			payload["payloadHash"] = body.PayloadHash
		}
		publish = func(iconPath string, iconUpdate bool) {
			// Copy so the icon update cannot mutate the already-published map.
			event := make(map[string]any, len(payload)+2)
			for key, value := range payload {
				event[key] = value
			}
			if iconPath != "" {
				event["iconPath"] = iconPath
			}
			if iconUpdate {
				event["iconUpdate"] = true
			}
			p.bus.Publish(events.TypeNotification, dev.ID(), event)
		}
		publish("", false)
	}

	// Apply per-app notification filter and popup policy.
	action := p.resolveAction(body.AppName)
	showPopup := !body.Silent && action != "silent" &&
		!p.notificationsHandled() && p.popups.Allows("notification")

	// KCDBar and other watchers need the real icon too. Publish it as an
	// additive follow-up event so the initial card is never delayed by a phone
	// icon transfer.
	wantEventIcon := p.bus != nil && p.cfg.FetchIcons &&
		p.bus.HasExplicitSubscribers(events.TypeNotification)
	if !showPopup && !wantEventIcon {
		return nil
	}

	// Format notification text, rendering conversation transcripts when present.
	text := body.Text
	if len(body.Conversation) > 0 {
		var lines []string
		for _, msg := range body.Conversation {
			if msg.Sender != "" {
				lines = append(lines, msg.Sender+": "+msg.Content)
			} else if msg.Content != "" {
				lines = append(lines, msg.Content)
			}
		}
		if len(lines) > 0 {
			text = strings.Join(lines, "\n")
		}
	}

	// Truncate text to keep notifications readable without splitting a UTF-8
	// rune, which would render a replacement character.
	if p.cfg.MaxBodyLength > 0 && len(text) > p.cfg.MaxBodyLength {
		text = truncateUTF8(text, p.cfg.MaxBodyLength) + "…"
	} else if p.cfg.MaxBodyLength == 0 && len(text) > 512 {
		// Maintain the old default limit if no config is set
		text = truncateUTF8(text, 512) + "…"
	}

	appName := nonAlphaNumeric.ReplaceAllString(body.AppName, "")
	title := body.Title
	if title == "" && body.GroupName != "" {
		title = body.GroupName
	}

	// Capture payload info before the goroutine — pkt may be released.
	var (
		hasIcon     = pkt.PayloadSize > 0 && pkt.PayloadTransferInfo != nil
		payloadSize = pkt.PayloadSize
		payloadPort int
		remoteIP    net.IP
		expectedFP  string
	)
	if hasIcon {
		payloadPort = pkt.PayloadTransferInfo.Port
		remoteIP = dev.RemoteIP()
		if remoteIP == nil {
			hasIcon = false
		} else {
			expectedFP = cert.PinnedFingerprint(dev.PeerCert())
		}
	}

	// Handlers must not block — all I/O in a goroutine.
	go func() {
		var iconPath string
		if wantEventIcon || (showPopup && p.cfg.ShowIcons) {
			dlCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			iconPath = p.fetchIcon(dlCtx, dev.ID(), appName, body.ID, remoteIP, payloadPort, payloadSize, hasIcon, expectedFP, body.PayloadHash)
		}
		if wantEventIcon && iconPath != "" && publish != nil {
			publish(iconPath, true)
		}
		if showPopup {
			p.sendDesktopNotification(dev.ID(), appName, body.ID, title, text, iconPath)
		}
	}()

	return nil
}

// truncateUTF8 limits a string to at most limit bytes without splitting a
// multibyte rune.
func truncateUTF8(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}
