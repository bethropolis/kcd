package notification

import (
	"context"
	"crypto/tls"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/transport"
)

var _ io.Closer = (*NotificationPlugin)(nil)

// NotificationPlugin handles incoming notifications and displays them on the desktop.
type NotificationPlugin struct {
	sidechannel transport.SidechannelOptions
	bus         *events.Bus
	tlsConfig   *tls.Config
	logger      log.Logger
	// notifs maps deviceID|body.ID -> tracked desktop notification. One
	// map under mu (not two sync.Maps) keeps the close-grace timer and the
	// desktop ID atomic with each other and makes the cap below exact.
	notifs         map[string]*trackedNotification
	iconDir        string            // temp dir for cached notification icons
	iconPaths      map[string]string // deviceID|notificationID -> last cached icon path
	cfg            config.NotificationPluginConfig
	canCloseNotifs bool // whether notify-send supports --print-id
	mu             sync.RWMutex
	filters        config.NotificationConfig
	newExec        func(ctx context.Context, name string, args ...string) *exec.Cmd
	backend        string
	goos           string
	handlers       atomic.Int64
	// iconSem bounds concurrent icon downloads (see maxConcurrentIconDownloads).
	iconSem chan struct{}
}

// AcquireNotificationHandler suppresses desktop popups until the returned release function runs.
func (p *NotificationPlugin) AcquireNotificationHandler() func() {
	p.handlers.Add(1)
	var once sync.Once
	return func() { once.Do(func() { p.handlers.Add(-1) }) }
}

func (p *NotificationPlugin) notificationsHandled() bool { return p.handlers.Load() > 0 }

// maxTrackedNotifications bounds tracked desktop notifications and cached
// icons. Entries are normally removed on cancel/dismiss; the cap covers
// missed cancellations so neither map (nor icon files) grows for the
// daemon's lifetime.
const maxTrackedNotifications = 256

type trackedNotification struct {
	desktopID  string
	closeTimer *time.Timer
}

func (p *NotificationPlugin) notifIDFor(key string) (string, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entry, ok := p.notifs[key]
	if !ok {
		return "", false
	}
	return entry.desktopID, true
}

func (p *NotificationPlugin) storeNotifID(key, desktopID string) {
	p.mu.Lock()
	if p.notifs == nil {
		p.notifs = make(map[string]*trackedNotification)
	}
	evictedIcon := ""
	if _, exists := p.notifs[key]; !exists && len(p.notifs) >= maxTrackedNotifications {
		evictedIcon = p.evictOldestLocked(key)
	}
	entry := p.notifs[key]
	if entry == nil {
		entry = &trackedNotification{}
		p.notifs[key] = entry
	}
	entry.desktopID = desktopID
	p.mu.Unlock()
	if evictedIcon != "" {
		_ = os.Remove(evictedIcon)
	}
}

func (p *NotificationPlugin) takeNotifID(key string) (string, bool) {
	p.mu.Lock()
	entry, ok := p.notifs[key]
	if ok {
		if entry.closeTimer != nil {
			entry.closeTimer.Stop()
		}
		delete(p.notifs, key)
	}
	p.mu.Unlock()
	if !ok {
		return "", false
	}
	return entry.desktopID, true
}

func (p *NotificationPlugin) stopPendingClose(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry, ok := p.notifs[key]; ok && entry.closeTimer != nil {
		entry.closeTimer.Stop()
		entry.closeTimer = nil
	}
}

func (p *NotificationPlugin) setPendingClose(key string, timer *time.Timer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry, ok := p.notifs[key]; ok {
		entry.closeTimer = timer
	}
}

// evictOldestLocked drops one tracked notification other than keepKey plus
// its cached icon (unlinked by the caller after unlocking via the returned
// path). Caller holds mu (write).
func (p *NotificationPlugin) evictOldestLocked(keepKey string) string {
	for key, entry := range p.notifs {
		if key == keepKey {
			continue
		}
		if entry.closeTimer != nil {
			entry.closeTimer.Stop()
		}
		delete(p.notifs, key)
		path := p.iconPaths[key]
		delete(p.iconPaths, key)
		return path
	}
	return ""
}

// Close removes the icon temp directory and stops deferred closes.
func (p *NotificationPlugin) Close() error {
	p.mu.Lock()
	iconDir := p.iconDir
	p.iconDir = ""
	for _, entry := range p.notifs {
		if entry.closeTimer != nil {
			entry.closeTimer.Stop()
		}
	}
	p.notifs = nil
	p.iconPaths = nil
	p.mu.Unlock()
	if iconDir != "" {
		_ = os.RemoveAll(iconDir)
	}
	return nil
}

// SetFilters atomically replaces the per-app notification filter map.
func (p *NotificationPlugin) SetFilters(f config.NotificationConfig) {
	p.mu.Lock()
	p.filters = f
	p.mu.Unlock()
}

// resolveAction returns the configured action for an app ("show" or "silent").
func (p *NotificationPlugin) resolveAction(appName string) string {
	p.mu.RLock()
	f := p.filters
	p.mu.RUnlock()
	if f == nil {
		return "show"
	}
	if action, ok := f[appName]; ok {
		return action
	}
	if def, ok := f["*"]; ok {
		return def
	}
	return "show"
}

// ConversationMessage represents a single message in a conversation notification.
type ConversationMessage struct {
	Sender  string `json:"sender"`
	Content string `json:"content"`
}

// NotificationBody represents the fields of a notification packet.
type NotificationBody struct {
	ID             string                `json:"id"`
	AppName        string                `json:"appName"`
	Title          string                `json:"title"`
	Text           string                `json:"text"`
	Ticker         string                `json:"ticker,omitempty"`
	Time           string                `json:"time,omitempty"`
	GroupName      string                `json:"groupName,omitempty"`
	Actions        []string              `json:"actions,omitempty"`
	Conversation   []ConversationMessage `json:"conversation,omitempty"`
	IsCancel       bool                  `json:"isCancel,omitempty"`
	IsClearable    bool                  `json:"isClearable,omitempty"`
	Silent         bool                  `json:"silent,omitempty"`
	RequestReplyId string                `json:"requestReplyId,omitempty"`
	PayloadHash    string                `json:"payloadHash,omitempty"`
}

// nonAlphaNumeric sanitises app names to be safe for exec / notify-send args.
var nonAlphaNumeric = regexp.MustCompile(`[^a-zA-Z0-9 ._-]`)
