package notification

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestSendDesktopNotificationUsesBoundedContext(t *testing.T) {
	var deadline time.Time
	var hasDeadline bool
	p := &NotificationPlugin{
		goos:    "linux",
		backend: "notify-send",
		newExec: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			deadline, hasDeadline = ctx.Deadline()
			return exec.CommandContext(ctx, "true")
		},
	}
	before := time.Now()
	p.sendDesktopNotification("dev1", "Test", "", "title", "body", "")
	if !hasDeadline {
		t.Fatal("notify exec context has no deadline")
	}
	if d := deadline.Sub(before); d <= 0 || d > notificationExecTimeout+time.Second {
		t.Fatalf("deadline in %v, want within %v", d, notificationExecTimeout)
	}
}
