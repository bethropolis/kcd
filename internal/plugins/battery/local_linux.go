//go:build linux

package battery

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var powerSupplyRoots = []string{
	"/sys/class/power_supply",
	"/sys/devices/platform/subsystem/power_supply",
}

func readLocalBattery() (int, bool, error) {
	for _, root := range powerSupplyRoots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "BAT") {
				continue
			}
			base := filepath.Join(root, e.Name())
			capRaw, err := os.ReadFile(filepath.Join(base, "capacity"))
			if err != nil {
				continue
			}
			capacity, err := strconv.Atoi(strings.TrimSpace(string(capRaw)))
			if err != nil {
				continue
			}
			statusRaw, _ := os.ReadFile(filepath.Join(base, "status"))
			return capacity, strings.TrimSpace(string(statusRaw)) == "Charging", nil
		}
	}
	return 0, false, errNoBattery
}
