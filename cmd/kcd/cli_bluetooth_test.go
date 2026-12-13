package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/ipc"
)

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

func TestRenderBluetoothListShowsOptionalDialFields(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled:       true,
		Available:     true,
		Backend:       "IOBluetooth",
		PowerOn:       true,
		LastDialError: "not_paired",
		Devices: []ipc.BluetoothStatusDevice{
			{Address: "AA:BB:CC:DD:EE:FF", Name: "Pixel", Paired: true, Connected: true, LinkOwned: true},
			{Address: "11:22:33:44:55:66", Paired: true, Connected: false},
		},
	}, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"Last dial error: not_paired", "LINK-OWNED"} {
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
