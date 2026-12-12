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

func TestCheckBluetoothDisabledDoesNotProbe(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = false
	check := checkBluetoothConfig(cfg, "BlueZ", func(context.Context, string) (bluetooth.Status, error) {
		t.Fatal("probe called while Bluetooth is disabled")
		return bluetooth.Status{}, nil
	})
	if !check.Pass {
		t.Fatalf("disabled check = %+v, want passing", check)
	}
}

func TestCheckBluetoothUnsupportedIsOptional(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	check := checkBluetoothConfig(cfg, "IOBluetooth", func(context.Context, string) (bluetooth.Status, error) {
		return bluetooth.Status{}, fmt.Errorf("%w: IOBluetooth framework unavailable", bluetooth.ErrUnsupported)
	})
	if check.Pass || !check.Optional {
		t.Fatalf("unsupported check = %+v, want optional non-failure", check)
	}
	if !strings.Contains(check.Name, "IOBluetooth") || !strings.Contains(check.Detail, "framework unavailable") {
		t.Fatalf("unsupported check = %+v, want backend and reason", check)
	}
}

func TestCheckBluetoothDarwinReportsPowerAndPairedCount(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	check := checkBluetoothConfig(cfg, "IOBluetooth", func(context.Context, string) (bluetooth.Status, error) {
		return bluetooth.Status{
			Backend: "IOBluetooth",
			PowerOn: true,
			Devices: []bluetooth.PairedDevice{
				{Address: "AA:BB:CC:DD:EE:FF", Paired: true},
				{Address: "11:22:33:44:55:66", Paired: true},
				{Address: "77:88:99:AA:BB:CC", Paired: false},
			},
		}, nil
	})
	if check.Name != "Bluetooth (IOBluetooth)" {
		t.Fatalf("check name = %q, want Bluetooth (IOBluetooth)", check.Name)
	}
	if !check.Pass || !strings.Contains(check.Detail, "powered on") || !strings.Contains(check.Detail, "2 paired") || !strings.Contains(check.Detail, "outgoing-only") {
		t.Fatalf("Bluetooth doctor check = %+v, want passing power/count/outgoing-only detail", check)
	}
}

func TestCheckBluetoothPoweredOffFails(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	check := checkBluetoothConfig(cfg, "IOBluetooth", func(context.Context, string) (bluetooth.Status, error) {
		return bluetooth.Status{
			PowerOn: false,
			Devices: []bluetooth.PairedDevice{{Address: "AA:BB:CC:DD:EE:FF", Paired: true}},
		}, nil
	})
	if check.Pass || check.Optional || !strings.Contains(check.Detail, "powered off") || !strings.Contains(check.Detail, "1 paired") {
		t.Fatalf("powered-off check = %+v, want required failure with power/count detail", check)
	}
}

func TestCheckBluetoothPermissionFailureNamesRemedy(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	check := checkBluetoothConfig(cfg, "IOBluetooth", func(context.Context, string) (bluetooth.Status, error) {
		return bluetooth.Status{}, errors.New("bluetooth: IOBluetooth: permission denied for paired devices")
	})
	if check.Pass || check.Optional {
		t.Fatalf("permission check = %+v, want required failure", check)
	}
	if !strings.Contains(check.Detail, "permission denied") || !strings.Contains(check.Detail, "Privacy & Security > Bluetooth") {
		t.Fatalf("permission check detail = %q, want cause plus remedy", check.Detail)
	}
}

// An unsupported macOS transport must stay optional and non-green: naming the
// IOBluetooth backend is not evidence that its permission and RFCOMM paths
// work, so doctor must not imply they were validated.
func TestCheckBluetoothDarwinUnsupportedStaysUnvalidated(t *testing.T) {
	for _, adapter := range []string{"", "hci9"} {
		t.Run("adapter="+adapter, func(t *testing.T) {
			cfg := config.Defaults()
			cfg.Bluetooth.Enabled = true
			cfg.Bluetooth.Adapter = adapter
			check := checkBluetoothConfig(cfg, "IOBluetooth", func(_ context.Context, gotAdapter string) (bluetooth.Status, error) {
				if gotAdapter != adapter {
					t.Fatalf("probe adapter = %q, want %q", gotAdapter, adapter)
				}
				return bluetooth.Status{}, fmt.Errorf("%w: IOBluetooth framework unavailable", bluetooth.ErrUnsupported)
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
	check := checkBluetoothConfig(cfg, "BlueZ", func(context.Context, string) (bluetooth.Status, error) {
		return bluetooth.Status{}, errors.New("adapter missing")
	})
	if check.Pass || check.Optional {
		t.Fatalf("probe error check = %+v, want required failure", check)
	}
}
