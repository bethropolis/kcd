// Package notify builds desktop notification commands for supported platforms.
package notify

import (
	"runtime"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/sysexec"
)

// Message contains the desktop notification fields shared by plugins.
type Message struct {
	AppName    string
	Title      string
	Body       string
	Urgency    string
	Icon       string
	UseUrgency bool
	UseIcon    bool
}

// Command returns the executable and argv for a desktop notification.
func Command(goos string, message Message) (string, []string) {
	if goos == "darwin" {
		return "osascript", []string{
			"-e", "on run argv",
			"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
			"-e", "end run",
			"--", message.Title, message.Body,
		}
	}
	args := []string{"-a", message.AppName}
	if message.Urgency != "" || message.UseUrgency {
		args = append(args, "-u", message.Urgency)
	}
	if message.Icon != "" || message.UseIcon {
		args = append(args, "-i", message.Icon)
	}
	return "notify-send", append(args, message.Title, message.Body)
}

// RunAsync shows a best-effort notification without blocking its caller.
func RunAsync(logger log.Logger, exec *sysexec.Exec, message Message) {
	if exec == nil {
		exec = sysexec.New(nil)
	}
	name, args := Command(runtime.GOOS, message)
	exec.RunAsync(logger, name, args...)
}
