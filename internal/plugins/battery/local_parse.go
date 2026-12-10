package battery

import (
	"fmt"
	"strconv"
	"strings"
)

func parsePMSetBattery(output []byte) (int, bool, error) {
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.Contains(line, "InternalBattery") {
			continue
		}
		fields := strings.Fields(line)
		charge := -1
		for _, field := range fields {
			field = strings.TrimSuffix(field, ";")
			if strings.HasSuffix(field, "%") {
				value, err := strconv.Atoi(strings.TrimSuffix(field, "%"))
				if err == nil && value >= 0 && value <= 100 {
					charge = value
					break
				}
			}
		}
		if charge < 0 {
			return 0, false, fmt.Errorf("battery: parse pmset charge from %q", line)
		}
		charging := false
		for _, state := range strings.Split(strings.ToLower(line), ";") {
			if strings.TrimSpace(state) == "charging" {
				charging = true
				break
			}
		}
		return charge, charging, nil
	}
	return 0, false, errNoBattery
}
