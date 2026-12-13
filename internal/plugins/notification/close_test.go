package notification

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestTrackedNotificationsStayBounded(t *testing.T) {
	p := &NotificationPlugin{notifs: make(map[string]*trackedNotification), iconPaths: make(map[string]string)}
	for i := range maxTrackedNotifications + 10 {
		p.storeNotifID("dev|n"+strconv.Itoa(i), "1")
	}
	p.mu.RLock()
	got := len(p.notifs)
	p.mu.RUnlock()
	if got > maxTrackedNotifications {
		t.Fatalf("tracked notifications = %d, want <= %d", got, maxTrackedNotifications)
	}
}

func TestForgetIconUnlinksFile(t *testing.T) {
	p := &NotificationPlugin{iconPaths: make(map[string]string)}
	path := filepath.Join(t.TempDir(), "icon.png")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	p.rememberIcon("dev|n1", path)
	p.forgetIcon("dev|n1")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("icon file still present after forgetIcon: %v", err)
	}
}

func TestCloseRemovesIconDirAndStopsTimers(t *testing.T) {
	p := &NotificationPlugin{iconDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(p.iconDir, "icon.png"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(time.Hour, func() {})
	p.storeNotifID("device|notification", "7")
	p.setPendingClose("device|notification", timer)

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.iconDir); !os.IsNotExist(err) {
		t.Fatalf("icon dir still exists after Close: %v", err)
	}
	if p.iconDir != "" {
		t.Fatal("iconDir not cleared after Close")
	}
	if timer.Stop() {
		t.Fatal("pending close timer was not stopped")
	}
}
