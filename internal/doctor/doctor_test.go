package doctor

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
)

// Port checks must report the configured tcp_port, not a hardcoded 1716.
func TestPortChecksUseConfiguredPort(t *testing.T) {
	const port = 1816
	udp := checkUDPPort(true, port)
	if udp.Name != fmt.Sprintf("port %d/udp open", port) || !udp.Pass {
		t.Errorf("udp check = %+v, want name port %d/udp open passing", udp, port)
	}
	tcp := checkTCPPort(true, port)
	if tcp.Name != fmt.Sprintf("port %d/tcp open", port) || !tcp.Pass {
		t.Errorf("tcp check = %+v, want name port %d/tcp open passing", tcp, port)
	}
}

func TestDarwinDesktopDependencies(t *testing.T) {
	available := map[string]bool{"osascript": true, "pbcopy": true, "pbpaste": true, "afplay": true}
	cfg := config.Defaults()
	cfg.DownloadDir = t.TempDir()
	checks := desktopDependencyChecks("darwin", false, cfg, func(name string) (string, error) {
		if available[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("missing")
	})
	if len(checks) != 5 {
		t.Fatalf("got %d dependency checks, want 5 without an SSHFS backend: %+v", len(checks), checks)
	}
	for _, check := range checks[:4] {
		if !check.Pass || check.Optional {
			t.Errorf("required macOS dependency check = %+v", check)
		}
	}
	if !checks[4].Pass || checks[4].Name != "download dir writable" {
		t.Errorf("download dir check = %+v, want passing writable probe", checks[4])
	}
	cfg.SFTP.Backend = "sshfs"
	sshfs := desktopDependencyChecks("darwin", false, cfg, func(name string) (string, error) {
		return "", errors.New("missing")
	})
	if len(sshfs) != 6 || sshfs[4].Pass || !sshfs[4].Optional || !strings.Contains(sshfs[4].Detail, "macFUSE") {
		t.Errorf("explicit SSHFS dependency check = %+v", sshfs)
	}
}

func TestLinuxDependencyChecksGateOnPlugins(t *testing.T) {
	missing := func(string) (string, error) { return "", errors.New("missing") }

	// Everything disabled: nothing is required.
	cfg := config.Defaults()
	cfg.Plugins = config.PluginConfig{}
	if checks := desktopDependencyChecks("linux", true, cfg, missing); len(checks) != 0 {
		t.Fatalf("disabled plugins produced checks: %+v", checks)
	}

	// Clipboard + lock + audio on Wayland: exact tools appear.
	cfg.Plugins.Clipboard = true
	cfg.Plugins.LockDevice = true
	cfg.Plugins.SystemVolume = true
	names := map[string]bool{}
	for _, check := range desktopDependencyChecks("linux", true, cfg, missing) {
		names[check.Name] = true
	}
	for _, want := range []string{"wl-copy", "wl-paste", "loginctl", "wpctl / pactl (audio)"} {
		if !names[want] {
			t.Errorf("missing check %q in %v", want, names)
		}
	}
	if names["sshfs"] {
		t.Error("sshfs checked while SFTP plugin disabled")
	}
}
