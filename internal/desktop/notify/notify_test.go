package notify

import (
	"reflect"
	"testing"
)

func TestCommand(t *testing.T) {
	tests := []struct {
		name    string
		goos    string
		message Message
		command string
		args    []string
	}{
		{
			name:    "Linux preserves common notification options",
			goos:    "linux",
			message: Message{AppName: "Phone", Title: "Hello", Body: "World", Urgency: "critical", Icon: "phone"},
			command: "notify-send",
			args:    []string{"-a", "Phone", "-u", "critical", "-i", "phone", "Hello", "World"},
		},
		{
			name:    "macOS passes hostile text as argv",
			goos:    "darwin",
			message: Message{AppName: "Phone", Title: "-x \"quoted\"\n🙂", Body: "-y 'body'\nemoji 🙂", Urgency: "critical", Icon: "phone"},
			command: "osascript",
			args: []string{
				"-e", "on run argv",
				"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
				"-e", "end run",
				"--", "-x \"quoted\"\n🙂", "-y 'body'\nemoji 🙂",
			},
		},
		{
			name:    "Linux retains explicitly empty option values",
			goos:    "linux",
			message: Message{Title: "Title", Body: "Body", UseUrgency: true, UseIcon: true},
			command: "notify-send",
			args:    []string{"-a", "", "-u", "", "-i", "", "Title", "Body"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			command, args := Command(tt.goos, tt.message)
			if command != tt.command || !reflect.DeepEqual(args, tt.args) {
				t.Fatalf("Command() = %q %#v, want %q %#v", command, args, tt.command, tt.args)
			}
		})
	}
}
