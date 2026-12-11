// Package doctor performs runtime dependency and configuration checks.
package doctor

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/protocol"
)

// Check is the result of a single diagnostic check.
type Check struct {
	Name     string
	Detail   string // shown on failure
	Pass     bool
	Optional bool
}

// Run performs all checks against the config at configPath (empty means the
// default path) and returns their results in order. The config is loaded
// once so every check diagnoses the selected instance, not the default one.
func Run(configPath string) []Check {
	if configPath == "" {
		configPath = config.DefaultConfigPath()
	}
	cfg, cfgErr := config.Load(configPath)
	if cfgErr != nil {
		cfg = config.Defaults()
	}
	checks := []Check{}

	daemonCheck := checkDaemon(cfg.SocketPath)
	checks = append(checks, daemonCheck)

	checks = append(checks, desktopDependencyChecks(runtime.GOOS, os.Getenv("WAYLAND_DISPLAY") != "", cfg, exec.LookPath)...)

	checks = append(checks, checkUDPPort(daemonCheck.Pass, protocol.DefaultDiscoveryPort))

	checks = append(checks, checkTCPPort(daemonCheck.Pass, tcpPortOf(cfg)))

	checks = append(checks, checkConfigFile(configPath))
	checks = append(checks, checkCertFile(cfg, cfgErr))
	checks = append(checks, checkBluetooth(cfg, cfgErr))

	return checks
}

// checkDownloadDirWritable probes the download dir with a temp file:
// macOS TCC can deny a LaunchAgent access to ~/Downloads even though the
// directory exists, which would fail every share receive.
func checkDownloadDirWritable(dir string) Check {
	name := "download dir writable"
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Check{Name: name, Optional: true, Detail: "cannot create " + dir + " (macOS TCC may block Downloads; grant Full Disk Access or set download_dir elsewhere)"}
	}
	tmp, err := os.CreateTemp(dir, ".kcd-doctor-*")
	if err != nil {
		return Check{Name: name, Optional: true, Detail: dir + " is not writable by this process (macOS TCC may block Downloads; grant Full Disk Access or set download_dir elsewhere)"}
	}
	_ = tmp.Close()
	_ = os.Remove(tmp.Name())
	return Check{Name: name, Pass: true}
}

func sftpBackendOf(cfg *config.Config) string {
	if cfg.SFTP.Backend == "" {
		return "auto"
	}
	return cfg.SFTP.Backend
}

func tcpPortOf(cfg *config.Config) int {
	if cfg.TCPPort == 0 {
		return protocol.DefaultTCPPort
	}
	return cfg.TCPPort
}

// desktopDependencyChecks verifies the exact tools the enabled plugins
// will invoke: irrelevant missing tools must not fail a healthy install.
func desktopDependencyChecks(goos string, wayland bool, cfg *config.Config, lookPath func(string) (string, error)) []Check {
	check := func(name, bin, hint string, optional bool) Check {
		_, err := lookPath(bin)
		return Check{Name: name, Detail: hint, Pass: err == nil, Optional: optional}
	}
	checkAny := func(name, hint string, optional bool, bins ...string) Check {
		for _, bin := range bins {
			if _, err := lookPath(bin); err == nil {
				return Check{Name: name, Pass: true, Optional: optional}
			}
		}
		return Check{Name: name, Detail: hint, Optional: optional}
	}
	plugins := cfg.Plugins
	notifyPlugins := plugins.Notification || plugins.Battery || plugins.Ping || plugins.Telephony || plugins.SMS
	if goos == "darwin" {
		var checks []Check
		if notifyPlugins || plugins.SystemVolume {
			checks = append(checks, check("osascript", "osascript", "macOS scripting support is unavailable", false))
		}
		if plugins.Clipboard {
			checks = append(checks,
				check("pbcopy", "pbcopy", "clipboard tools are unavailable", false),
				check("pbpaste", "pbpaste", "clipboard tools are unavailable", false))
		}
		if plugins.FindThisDevice {
			checks = append(checks, check("afplay", "afplay", "macOS audio playback is unavailable", false))
		}
		if plugins.SFTP && sftpBackendOf(cfg) == "sshfs" {
			checks = append(checks, check("sshfs (SFTP)", "sshfs", "install a macFUSE-compatible sshfs and macFUSE", true))
		}
		if plugins.Share {
			checks = append(checks, checkDownloadDirWritable(cfg.DownloadDir))
		}
		return checks
	}
	var checks []Check
	if notifyPlugins {
		checks = append(checks, check("notify-send", "notify-send", "install libnotify-bin", false))
	}
	if plugins.Clipboard {
		if wayland {
			// Reads use wl-paste, writes wl-copy: both are required.
			checks = append(checks,
				check("wl-copy", "wl-copy", "install wl-clipboard for Wayland clipboard writes", false),
				check("wl-paste", "wl-paste", "install wl-clipboard for Wayland clipboard reads", false))
		} else {
			checks = append(checks, check("xclip", "xclip", "install xclip for X11 clipboard", false))
		}
	}
	if plugins.SFTP && sftpBackendOf(cfg) != "native" {
		checks = append(checks, check("sshfs", "sshfs", "install sshfs", false))
	}
	if plugins.Mousepad || plugins.Presenter {
		checks = append(checks, checkAny("ydotool / xdotool", "install ydotool (Wayland) or xdotool (X11)", false, "ydotool", "xdotool"))
		if wayland {
			checks = append(checks, check("wtype", "wtype", "install wtype for Wayland keyboard input", false))
		}
	}
	if plugins.SystemVolume || plugins.FindThisDevice {
		checks = append(checks, checkAny("wpctl / pactl (audio)", "install wpctl (WirePlumber) or pactl (PulseAudio)", false, "wpctl", "pactl"))
	}
	if plugins.LockDevice {
		checks = append(checks, check("loginctl", "loginctl", "install systemd loginctl for session locking", false))
	}
	return checks
}

// Doctor probe budgets: the socket dial gets 1s, the whole probe 2s.
const (
	doctorDialTimeout  = 1 * time.Second
	doctorProbeTimeout = 2 * time.Second
)

func checkDaemon(socketPath string) Check {
	if socketPath == "" {
		socketPath = config.DefaultSocketPath()
	}
	dialer := net.Dialer{Timeout: doctorDialTimeout}
	ctx, cancel := context.WithTimeout(context.Background(), doctorProbeTimeout)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "unix", socketPath)
	if err == nil {
		conn.Close()
		return Check{Name: "daemon running", Pass: true}
	}
	return Check{Name: "daemon running", Detail: "daemon not reachable at " + socketPath, Pass: false}
}

func checkUDPPort(daemonRunning bool, port int) Check {
	name := fmt.Sprintf("port %d/udp open", port)
	if daemonRunning {
		return Check{Name: name, Pass: true}
	}
	var lc net.ListenConfig
	l, err := lc.ListenPacket(context.Background(), "udp", fmt.Sprintf(":%d", port))
	if err != nil {
		return Check{Name: name, Detail: "port is blocked or in use: " + err.Error(), Pass: false}
	}
	l.Close()
	return Check{Name: name, Pass: true}
}

func checkTCPPort(daemonRunning bool, port int) Check {
	name := fmt.Sprintf("port %d/tcp open", port)
	if daemonRunning {
		return Check{Name: name, Pass: true}
	}
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return Check{Name: name, Detail: "port is blocked or in use: " + err.Error(), Pass: false}
	}
	l.Close()
	return Check{Name: name, Pass: true}
}

func checkConfigFile(path string) Check {
	if _, err := os.Stat(path); err == nil {
		return Check{Name: "config file readable", Pass: true}
	}
	// Missing before first run is normal: the daemon works on defaults.
	return Check{Name: "config file readable", Detail: "not found at " + path + " (using defaults)", Optional: true}
}

func checkCertFile(cfg *config.Config, cfgErr error) Check {
	if cfgErr != nil {
		return Check{Name: "cert file exists", Detail: "could not load config: " + cfgErr.Error(), Pass: false}
	}
	if _, err := os.Stat(cfg.CertFile); err == nil {
		return Check{Name: "cert file exists", Pass: true}
	}
	// Missing before first run is normal: generated on first daemon start.
	return Check{Name: "cert file exists", Detail: "not found at " + cfg.CertFile + " (will be generated on first daemon start)", Optional: true}
}

func checkBluetooth(cfg *config.Config, cfgErr error) Check {
	if cfgErr != nil {
		return Check{Name: "Bluetooth (BlueZ)", Detail: "could not load config: " + cfgErr.Error(), Pass: false}
	}
	if !cfg.Bluetooth.Enabled {
		return Check{Name: "Bluetooth (BlueZ)", Detail: "disabled in config", Pass: true}
	}
	ctx, cancel := context.WithTimeout(context.Background(), doctorProbeTimeout)
	defer cancel()
	if err := bluetooth.Probe(ctx, cfg.Bluetooth.Adapter); err != nil {
		return Check{Name: "Bluetooth (BlueZ)", Detail: err.Error(), Pass: false}
	}
	return Check{Name: "Bluetooth (BlueZ)", Pass: true}
}
