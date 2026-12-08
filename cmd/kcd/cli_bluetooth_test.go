package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/ipc"
)

type fakeConfigSetter struct {
	values map[string]any
	err    error
	calls  int
}

func (f *fakeConfigSetter) ConfigSet(values map[string]any) error {
	f.calls++
	f.values = values
	return f.err
}

func dialError() error {
	return &net.OpError{Op: "dial", Net: "unix", Err: errors.New("connection refused")}
}

func TestRenderBluetoothListDisabled(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled: false,
		Backend: "BlueZ",
		Devices: []ipc.BluetoothStatusDevice{},
	}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "disabled in config") {
		t.Fatalf("output = %q, want a disabled message", out.String())
	}
}

func TestRenderBluetoothListUnavailable(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: false,
		Backend:   "IOBluetooth",
		Note:      "Bluetooth profile is not registered; LAN remains active",
		Devices:   []ipc.BluetoothStatusDevice{},
	}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "not registered") {
		t.Fatalf("output = %q, want the daemon note", out.String())
	}
}

func TestRenderBluetoothListEmpty(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: true,
		Backend:   "BlueZ",
		Devices:   []ipc.BluetoothStatusDevice{},
	}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No paired OS Bluetooth devices found") {
		t.Fatalf("output = %q, want an empty-list message", out.String())
	}
}

func TestRenderBluetoothListTable(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: true,
		Backend:   "BlueZ",
		PowerOn:   true,
		Devices: []ipc.BluetoothStatusDevice{
			{Address: "AA:BB:CC:DD:EE:FF", Name: "Pixel", Paired: true, Connected: true},
			{Address: "11:22:33:44:55:66", Paired: true, Connected: false},
		},
	}, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"ADDRESS", "NAME", "PAIRED", "CONNECTED", "AA:BB:CC:DD:EE:FF", "Pixel", "yes", "11:22:33:44:55:66", "—"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestRenderBluetoothListJSON(t *testing.T) {
	var out bytes.Buffer
	status := &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: true,
		Backend:   "BlueZ",
		PowerOn:   true,
		Devices: []ipc.BluetoothStatusDevice{{
			Address: "AA:BB:CC:DD:EE:FF", Name: "Pixel", Paired: true, Connected: true,
		}},
	}
	if err := renderBluetoothList(&out, status, true); err != nil {
		t.Fatal(err)
	}
	var decoded ipc.BluetoothStatusResponse
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.Enabled || len(decoded.Devices) != 1 || decoded.Devices[0].Address != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("decoded = %+v", decoded)
	}
	for _, forbidden := range []string{"certificate", "cert_fp", "fingerprint", "password"} {
		if strings.Contains(strings.ToLower(out.String()), forbidden) {
			t.Errorf("JSON output leaks %q: %s", forbidden, out.String())
		}
	}
}

func TestApplyBluetoothSettingUsesRunningDaemon(t *testing.T) {
	dir := t.TempDir()
	setter := &fakeConfigSetter{}
	var out bytes.Buffer
	if err := applyBluetoothSetting(setter, filepath.Join(dir, "kcd.toml"), true, &out); err != nil {
		t.Fatal(err)
	}
	if setter.calls != 1 || setter.values["bluetooth.enabled"] != true {
		t.Fatalf("ConfigSet calls = %d, values = %#v", setter.calls, setter.values)
	}
	if !strings.Contains(out.String(), "Restart the daemon") {
		t.Fatalf("output = %q, want a restart instruction", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "kcd.toml.d")); !os.IsNotExist(err) {
		t.Fatalf("daemon path wrote a drop-in: %v", err)
	}
}

func TestApplyBluetoothSettingWritesDropInWithoutDaemon(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kcd.toml")
	setter := &fakeConfigSetter{err: dialError()}
	var out bytes.Buffer
	if err := applyBluetoothSetting(setter, path, true, &out); err != nil {
		t.Fatal(err)
	}
	dropIn := filepath.Join(filepath.Dir(path), "kcd.toml.d", "90-bluetooth.toml")
	if _, err := os.Stat(dropIn); err != nil {
		t.Fatalf("drop-in not written: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Bluetooth.Enabled {
		t.Fatal("drop-in did not enable Bluetooth")
	}
	if !strings.Contains(out.String(), "daemon not running") || !strings.Contains(out.String(), "Start the daemon") {
		t.Fatalf("output = %q, want the restart instruction", out.String())
	}

	out.Reset()
	if err := applyBluetoothSetting(setter, path, false, &out); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Bluetooth.Enabled {
		t.Fatal("drop-in did not disable Bluetooth")
	}
}

func TestApplyBluetoothSettingDoesNotFallbackOnRejection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kcd.toml")
	setter := &fakeConfigSetter{err: errors.New("configuration key is not writable")}
	err := applyBluetoothSetting(setter, path, true, &bytes.Buffer{})
	if err == nil {
		t.Fatal("a daemon rejection was swallowed")
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(path), "kcd.toml.d")); !os.IsNotExist(statErr) {
		t.Fatalf("a rejected daemon request still wrote config: %v", statErr)
	}
}

func TestApplyBluetoothSettingRemovesDropInWhenConfigInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kcd.toml")
	if err := os.WriteFile(path, []byte("[bluetooth]\nenabled = \"yes\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setter := &fakeConfigSetter{err: dialError()}
	if err := applyBluetoothSetting(setter, path, true, &bytes.Buffer{}); err == nil {
		t.Fatal("invalid config was accepted")
	}
	dropIn := filepath.Join(filepath.Dir(path), "kcd.toml.d", "90-bluetooth.toml")
	if _, err := os.Stat(dropIn); !os.IsNotExist(err) {
		t.Fatalf("partial drop-in left behind: %v", err)
	}
}
