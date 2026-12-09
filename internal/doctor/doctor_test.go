package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func TestDoctorUsesSelectedConfigPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kcd.toml")
	if err := os.WriteFile(path, []byte("tcp_port = 1740\n[bluetooth]\nenabled = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := configuredTCPPort(path); got != 1740 {
		t.Fatalf("configuredTCPPort(%q) = %d, want 1740", path, got)
	}
	check := checkBluetoothPath(path, "test", func(context.Context, string) error { return nil })
	if !check.Pass || check.Name != "Bluetooth (test)" {
		t.Fatalf("selected-config Bluetooth check = %+v, want passing test backend", check)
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

func TestCheckBluetoothDarwinReportsOutgoingOnly(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	check := checkBluetoothConfig(cfg, "IOBluetooth", func(context.Context, string) error { return nil })
	if !check.Pass || !strings.Contains(check.Detail, "outgoing-only") {
		t.Fatalf("Bluetooth doctor check = %+v, want passing outgoing-only status", check)
	}
}

// A macOS build that still reports an unsupported transport must stay
// optional and non-green: compilation is not evidence that the IOBluetooth
// permission and RFCOMM paths work, so doctor must not imply they were
// validated. This is replaced by real status output only once the backend and
// its native test matrix exist.
func TestCheckBluetoothDarwinUnsupportedStaysUnvalidated(t *testing.T) {
	for _, adapter := range []string{"", "hci9"} {
		t.Run("adapter="+adapter, func(t *testing.T) {
			cfg := config.Defaults()
			cfg.Bluetooth.Enabled = true
			cfg.Bluetooth.Adapter = adapter
			check := checkBluetoothConfig(cfg, "IOBluetooth", func(_ context.Context, gotAdapter string) error {
				if gotAdapter != adapter {
					t.Fatalf("probe adapter = %q, want %q", gotAdapter, adapter)
				}
				return fmt.Errorf("%w: IOBluetooth transport is not implemented on macOS yet", bluetooth.ErrUnsupported)
			})
			if check.Name != "Bluetooth (IOBluetooth)" {
				t.Fatalf("check name = %q, want the IOBluetooth backend name", check.Name)
			}
			if check.Pass {
				t.Fatalf("unsupported macOS check passed: %+v", check)
			}
			if !check.Optional {
				t.Fatalf("unsupported macOS check must be optional: %+v", check)
			}
			if check.Detail == "" {
				t.Fatal("unsupported macOS check has no reason")
			}
		})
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

func TestCheckConfigFileSuggestsInit(t *testing.T) {
	check := checkConfigFile(filepath.Join(t.TempDir(), "missing.toml"))
	if check.Pass {
		t.Fatalf("missing config check = %+v, want a failure", check)
	}
	if !strings.Contains(check.Detail, "kcd config init") || !strings.Contains(check.Detail, "kcd bluetooth enable") {
		t.Fatalf("detail = %q, want actionable commands", check.Detail)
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
