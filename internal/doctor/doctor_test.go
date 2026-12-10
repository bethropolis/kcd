package doctor

import (
	"errors"
	"fmt"
	"strings"
	"testing"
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
	checks := desktopDependencyChecks("darwin", false, "auto", func(name string) (string, error) {
		if available[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("missing")
	})
	if len(checks) != 4 {
		t.Fatalf("got %d dependency checks, want 4 without an SSHFS backend", len(checks))
	}
	for _, check := range checks[:4] {
		if !check.Pass || check.Optional {
			t.Errorf("required macOS dependency check = %+v", check)
		}
	}
	sshfs := desktopDependencyChecks("darwin", false, "sshfs", func(name string) (string, error) {
		return "", errors.New("missing")
	})
	if len(sshfs) != 5 || sshfs[4].Pass || !sshfs[4].Optional || !strings.Contains(sshfs[4].Detail, "macFUSE") {
		t.Errorf("explicit SSHFS dependency check = %+v", sshfs)
	}
}
