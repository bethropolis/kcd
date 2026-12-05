package main

import (
	"testing"

	"github.com/bethropolis/kcd/internal/device"
)

func TestDeviceAddress(t *testing.T) {
	tests := []struct {
		name string
		dev  device.DeviceInfo
		want string
	}{
		{"bluetooth address wins", device.DeviceInfo{Transport: "bluetooth", BluetoothAddress: "AA:BB:CC:DD:EE:FF", LastIP: "192.0.2.1"}, "bt:AA:BB:CC:DD:EE:FF"},
		{"bluetooth without transport falls back to address", device.DeviceInfo{BluetoothAddress: "AA:BB:CC:DD:EE:FF"}, "bt:AA:BB:CC:DD:EE:FF"},
		{"lan address includes port", device.DeviceInfo{LastIP: "192.0.2.1", LastPort: 1716}, "192.0.2.1:1716"},
		{"lan address without port", device.DeviceInfo{LastIP: "192.0.2.1"}, "192.0.2.1"},
		{"unknown address", device.DeviceInfo{}, "—"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := deviceAddress(tc.dev); got != tc.want {
				t.Errorf("deviceAddress() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFilterDevices(t *testing.T) {
	online := device.DeviceInfo{ID: "on", State: device.StatePaired, Connected: true}
	offline := device.DeviceInfo{ID: "off", State: device.StatePaired, Connected: false}
	stranger := device.DeviceInfo{ID: "stranger", State: device.StateUnpaired, Connected: true}
	bt := device.DeviceInfo{
		ID:               "bt",
		State:            device.StatePaired,
		Connected:        true,
		Transport:        "bluetooth",
		BluetoothAddress: "AA:BB:CC:DD:EE:FF",
	}
	all := []device.DeviceInfo{online, offline, stranger, bt}

	ids := func(devs []device.DeviceInfo) []string {
		var out []string
		for _, d := range devs {
			out = append(out, d.ID)
		}
		return out
	}
	same := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}

	for _, tc := range []struct {
		name      string
		paired    bool
		connected bool
		bluetooth bool
		want      []string
	}{
		{"no flags passes everything through", false, false, false, []string{"on", "off", "stranger", "bt"}},
		{"paired keeps offline pairs, hides strangers", true, false, false, []string{"on", "off", "bt"}},
		{"connected requires paired and live", false, true, false, []string{"on", "bt"}},
		{"both flags intersect", true, true, false, []string{"on", "bt"}},
		{"bluetooth keeps only the bluetooth transport", false, false, true, []string{"bt"}},
		{"bluetooth intersects paired", true, false, true, []string{"bt"}},
		{"bluetooth intersects connected", false, true, true, []string{"bt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ids(filterDevices(all, tc.paired, tc.connected, tc.bluetooth)); !same(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
