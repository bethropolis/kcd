package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/bluetooth"
)

func TestCapabilityLabel(t *testing.T) {
	rssi := int16(-40)
	tests := []struct {
		name   string
		device bluetooth.DiscoveredDevice
		want   string
	}{
		{"capable", bluetooth.DiscoveredDevice{KCDCapable: true}, "yes"},
		{"resolved without service", bluetooth.DiscoveredDevice{ServicesResolved: true}, "no"},
		{"uuids without match", bluetooth.DiscoveredDevice{UUIDs: []string{"00001101-0000-1000-8000-00805f9b34fb"}}, "no"},
		{"unknown", bluetooth.DiscoveredDevice{RSSI: &rssi}, "?"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := capabilityLabel(test.device); got != test.want {
				t.Fatalf("capabilityLabel = %q, want %q", got, test.want)
			}
		})
	}
}

func TestFilterKCDDevices(t *testing.T) {
	devices := []bluetooth.DiscoveredDevice{
		{Address: "AA:BB:CC:DD:EE:FF", KCDCapable: true},
		{Address: "11:22:33:44:55:66"},
	}
	filtered := filterKCDDevices(devices)
	if len(filtered) != 1 || filtered[0].Address != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("filtered = %+v", filtered)
	}
}

func TestWriteScanTable(t *testing.T) {
	rssi := int16(-42)
	devices := []bluetooth.DiscoveredDevice{
		{
			Address:    "AA:BB:CC:DD:EE:FF",
			Name:       "Pixel 8 Pro",
			Paired:     true,
			Connected:  true,
			KCDCapable: true,
			RSSI:       &rssi,
		},
		{Address: "11:22:33:44:55:66", Name: "Unknown"},
	}
	var out bytes.Buffer
	writeScanTable(&out, devices)
	text := out.String()
	for _, want := range []string{
		"ADDRESS", "NAME", "PAIRED", "CONNECTED", "KCD", "RSSI",
		"AA:BB:CC:DD:EE:FF", "Pixel 8 Pro", "yes", "-42",
		"11:22:33:44:55:66", "?", "—",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("table missing %q:\n%s", want, text)
		}
	}
}

func TestTruncateNamePreservesUTF8(t *testing.T) {
	if got := truncateName("Pixel 📱", 6); got != "Pixel…" {
		t.Fatalf("truncateName = %q", got)
	}
}

func TestWriteScanTableEmpty(t *testing.T) {
	var out bytes.Buffer
	writeScanTable(&out, nil)
	if !strings.Contains(out.String(), "No Bluetooth devices found") {
		t.Fatalf("unexpected output: %q", out.String())
	}
}
