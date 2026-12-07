package doctor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/bluetooth"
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

func TestCheckBluetoothDisabledDoesNotProbe(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = false
	check := checkBluetoothConfig(cfg, "BlueZ", func(context.Context, string) error {
		t.Fatal("probe called while Bluetooth is disabled")
		return nil
	})
	if !check.Pass {
		t.Fatalf("disabled check = %+v, want passing", check)
	}
}

func TestCheckBluetoothUnsupportedIsOptional(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	check := checkBluetoothConfig(cfg, "IOBluetooth", func(context.Context, string) error {
		return fmt.Errorf("%w: IOBluetooth transport is not implemented on macOS yet", bluetooth.ErrUnsupported)
	})
	if check.Pass || !check.Optional {
		t.Fatalf("unsupported check = %+v, want optional non-failure", check)
	}
	if !strings.Contains(check.Name, "IOBluetooth") || !strings.Contains(check.Detail, "not implemented") {
		t.Fatalf("unsupported check = %+v, want backend and reason", check)
	}
}

func TestCheckBluetoothProbeErrorFails(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	check := checkBluetoothConfig(cfg, "BlueZ", func(context.Context, string) error {
		return errors.New("adapter missing")
	})
	if check.Pass || check.Optional {
		t.Fatalf("probe error check = %+v, want required failure", check)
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
