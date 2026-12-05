package notification

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCloseRemovesIconDirAndStopsTimers(t *testing.T) {
	p := &NotificationPlugin{iconDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(p.iconDir, "icon.png"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(time.Hour, func() {})
	p.pendingCloses.Store("device|notification", timer)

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
