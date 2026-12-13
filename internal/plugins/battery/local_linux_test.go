//go:build linux

package battery

import "testing"

func TestLocalBatteryRead(t *testing.T) {
	charge, charging, err := readLocalBattery()
	if err != nil {
		t.Logf("no local battery (expected on desktops): %v", err)
		return
	}
	if charge < 0 || charge > 100 {
		t.Errorf("battery charge out of range: %d", charge)
	}
	t.Logf("local battery: %d%% (charging=%v)", charge, charging)
}
