package main

import "strings"

// example is one copy-pasteable usage line for a command's help. Cmd has
// no "$ " prompt; Note is an optional dim comment above it.
type example struct {
	Cmd  string
	Note string
}

// helpExamples maps full command paths ("kcd sms send") to examples shown
// at the end of that command's help. Every visible command has at least
// one. Placeholders only: never real device IDs, tokens, or addresses.
var helpExamples = map[string][]example{
	"kcd": {
		{Cmd: "kcd daemon", Note: "Start the daemon"},
		{Cmd: "kcd pair", Note: "Listen for pairing requests"},
		{Cmd: "kcd devices", Note: "List paired devices"},
		{Cmd: "kcd ping <device-id>", Note: "Send a test notification"},
	},
	"kcd daemon": {
		{Cmd: "kcd --log-level debug daemon", Note: "Start with debug logging"},
	},
	"kcd devices": {
		{Cmd: "kcd devices"},
		{Cmd: "kcd devices --connected --json", Note: "Connected devices as JSON"},
		{Cmd: "kcd devices --os-bonds", Note: "List OS Bluetooth bonds"},
	},
	"kcd connect": {
		{Cmd: "kcd connect 192.168.1.50", Note: "Connect over LAN"},
		{Cmd: "kcd connect AA:BB:CC:DD:EE:FF", Note: "Connect over Bluetooth"},
	},
	"kcd pair": {
		{Cmd: "kcd pair", Note: "Listen for a pairing request"},
		{Cmd: "kcd pair <device-id>", Note: "Request pairing with a known device"},
		{Cmd: "kcd pair --bluetooth AA:BB:CC:DD:EE:FF", Note: "Pair over Bluetooth"},
	},
	"kcd unpair": {
		{Cmd: "kcd unpair <device-id>"},
	},
	"kcd ping": {
		{Cmd: "kcd ping", Note: "Ping the connected phone"},
		{Cmd: "kcd ping <device-id>"},
	},
	"kcd battery": {
		{Cmd: "kcd battery"},
		{Cmd: "kcd battery --json <device-id>"},
	},
	"kcd connectivity": {
		{Cmd: "kcd connectivity <device-id>", Note: "Show the phone's signal strength"},
	},
	"kcd watch": {
		{Cmd: "kcd watch", Note: "Stream events in human-readable form"},
		{Cmd: "kcd watch --events battery.update,device.connected --json", Note: "Filtered NDJSON events"},
	},
	"kcd share": {
		{Cmd: "kcd share <device-id> ~/Pictures/photo.jpg", Note: "Send a file to the phone"},
	},
	"kcd clipboard": {
		{Cmd: "kcd clipboard", Note: "Push local clipboard text to the phone"},
		{Cmd: `kcd clipboard "itel RS4"`, Note: "Push clipboard text to a device by name"},
		{Cmd: "kcd clipboard --watch", Note: "Keep syncing clipboard changes"},
	},
	"kcd lock": {
		{Cmd: "kcd lock <device-id>", Note: "Lock the phone screen"},
	},
	"kcd unlock": {
		{Cmd: "kcd unlock <device-id>", Note: "Unlock the phone screen"},
	},
	"kcd findmyphone": {
		{Cmd: "kcd findmyphone <device-id>", Note: "Ring the phone"},
	},
	"kcd reply": {
		{Cmd: "kcd reply <device-id> <notification-id> \"Thanks!\"", Note: "Reply to a notification"},
	},
	"kcd dismiss": {
		{Cmd: "kcd dismiss <device-id> <notification-id>", Note: "Dismiss a notification"},
	},
	"kcd notify": {
		{Cmd: "kcd notify dismiss <device-id> <notification-id>", Note: "Dismiss a notification"},
		{Cmd: "kcd notify reply <device-id> <notification-id> \"Thanks!\"", Note: "Reply to a notification"},
	},
	"kcd notify action": {
		{Cmd: "kcd notify action <device-id> <notification-id> <action-key>", Note: "Trigger a notification action"},
	},
	"kcd notify reply": {
		{Cmd: "kcd notify reply <device-id> <notification-id> \"Thanks!\""},
	},
	"kcd notify dismiss": {
		{Cmd: "kcd notify dismiss <device-id> <notification-id>"},
	},
	"kcd call": {
		{Cmd: "kcd call mute <device-id>", Note: "Silence an incoming call"},
	},
	"kcd call mute": {
		{Cmd: "kcd call mute <device-id>"},
	},
	"kcd contacts": {
		{Cmd: "kcd contacts list <device-id>", Note: "List cached contacts"},
		{Cmd: "kcd contacts sync <device-id>", Note: "Request a contacts sync"},
	},
	"kcd contacts sync": {
		{Cmd: "kcd contacts sync <device-id>"},
	},
	"kcd contacts list": {
		{Cmd: "kcd contacts list <device-id>"},
	},
	"kcd contacts clear": {
		{Cmd: "kcd contacts clear <device-id>"},
	},
	"kcd version": {
		{Cmd: "kcd version"},
		{Cmd: "kcd version --json", Note: "Capabilities as JSON"},
	},
	"kcd dbus": {
		{Cmd: "kcd dbus", Note: "Start the D-Bus compatibility adapter"},
	},
	"kcd doctor": {
		{Cmd: "kcd doctor"},
		{Cmd: "kcd --config ~/.config/kcd/kcd.toml doctor", Note: "Check a specific config file"},
	},
	"kcd status": {
		{Cmd: "kcd status"},
	},
	"kcd config": {
		{Cmd: "kcd config check", Note: "Validate the configuration"},
		{Cmd: "kcd config show", Note: "Show the effective configuration"},
		{Cmd: "kcd config path", Note: "Show lookup paths"},
	},
	"kcd config check": {
		{Cmd: "kcd config check"},
	},
	"kcd config path": {
		{Cmd: "kcd config path"},
	},
	"kcd config show": {
		{Cmd: "kcd config show"},
	},
	"kcd config defaults": {
		{Cmd: "kcd config defaults", Note: "Print effective default configuration"},
	},
	"kcd sms": {
		{Cmd: "kcd sms send <device-id> +15551234567 \"On my way\"", Note: "Send a text message"},
		{Cmd: "kcd sms conversations <device-id>", Note: "List conversation threads"},
	},
	"kcd sms send": {
		{Cmd: "kcd sms send <device-id> +15551234567 \"On my way\""},
	},
	"kcd sms conversations": {
		{Cmd: "kcd sms conversations <device-id>"},
	},
	"kcd sms conversation": {
		{Cmd: "kcd sms conversation <device-id> <thread-id>", Note: "Show one thread's messages"},
	},
	"kcd sms attachment": {
		{Cmd: "kcd sms attachment <device-id> <message-id>", Note: "Download an MMS attachment"},
	},
	"kcd sftp": {
		{Cmd: "kcd sftp mount <device-id>", Note: "Mount the phone's storage"},
		{Cmd: "kcd sftp volumes <device-id>", Note: "List storage volumes"},
	},
	"kcd sftp request": {
		{Cmd: "kcd sftp request <device-id>"},
	},
	"kcd sftp info": {
		{Cmd: "kcd sftp info <device-id>", Note: "Show cached connection details"},
	},
	"kcd sftp volumes": {
		{Cmd: "kcd sftp volumes <device-id>"},
	},
	"kcd sftp mount": {
		{Cmd: "kcd sftp mount <device-id>"},
	},
	"kcd sftp unmount": {
		{Cmd: "kcd sftp unmount <device-id>"},
	},
	"kcd sftp browse": {
		{Cmd: "kcd sftp browse <device-id>"},
	},
	"kcd mpris": {
		{Cmd: "kcd mpris status", Note: "Show what's playing"},
		{Cmd: "kcd mpris list", Note: "List active players"},
	},
	"kcd mpris list": {
		{Cmd: "kcd mpris list"},
	},
	"kcd mpris status": {
		{Cmd: "kcd mpris status"},
	},
	"kcd mpris play": {
		{Cmd: "kcd mpris play <device-id>"},
	},
	"kcd mpris pause": {
		{Cmd: "kcd mpris pause <device-id>"},
	},
	"kcd mpris toggle": {
		{Cmd: "kcd mpris toggle <device-id>"},
	},
	"kcd mpris next": {
		{Cmd: "kcd mpris next <device-id>"},
	},
	"kcd mpris previous": {
		{Cmd: "kcd mpris previous <device-id>"},
	},
	"kcd mpris stop": {
		{Cmd: "kcd mpris stop <device-id>"},
	},
	"kcd mpris volume": {
		{Cmd: "kcd mpris volume <device-id> 50", Note: "Set player volume (0-100)"},
	},
	"kcd mpris seek": {
		{Cmd: "kcd mpris seek <device-id> +30s", Note: "Seek forward 30 seconds"},
	},
	"kcd mpris raw": {
		{Cmd: "kcd mpris raw <device-id>", Note: "Dump raw player state as JSON"},
	},
	"kcd volume": {
		{Cmd: "kcd volume list <device-id>", Note: "List audio sinks"},
		{Cmd: "kcd volume set <device-id> <sink-name> 50", Note: "Set a sink's volume"},
	},
	"kcd volume list": {
		{Cmd: "kcd volume list <device-id>"},
	},
	"kcd volume set": {
		{Cmd: "kcd volume set <device-id> <sink-name> 50"},
	},
	"kcd volume mute": {
		{Cmd: "kcd volume mute <device-id> <sink-name>"},
	},
	"kcd run": {
		{Cmd: "kcd run list <device-id>", Note: "List available remote commands"},
		{Cmd: "kcd run exec <device-id> <command-key>", Note: "Execute a command by key"},
	},
	"kcd run list": {
		{Cmd: "kcd run list <device-id>"},
	},
	"kcd run exec": {
		{Cmd: "kcd run exec <device-id> <command-key>"},
	},
}

// renderExamples formats the EXAMPLES block for a full command path, or
// "" when the path has no registered examples.
func renderExamples(path string) string {
	examples, ok := helpExamples[path]
	if !ok || len(examples) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("EXAMPLES:\n")
	for i, ex := range examples {
		if i > 0 {
			b.WriteString("\n")
		}
		if ex.Note != "" {
			b.WriteString("   # " + ex.Note + "\n")
		}
		b.WriteString("   " + ex.Cmd + "\n")
	}
	return b.String()
}
