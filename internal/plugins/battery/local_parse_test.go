package battery

import (
	"errors"
	"testing"
)

func TestParsePMSetBattery(t *testing.T) {
	tests := []struct {
		name      string
		output    string
		charge    int
		charging  bool
		noBattery bool
	}{
		{name: "charging", output: "Now drawing from 'AC Power'\n -InternalBattery-0 (id=123)\t82%; charging; 0:25 remaining present: true\n", charge: 82, charging: true},
		{name: "discharging", output: "Now drawing from 'Battery Power'\n -InternalBattery-0 (id=123)\t61%; discharging; 2:30 remaining present: true\n", charge: 61},
		{name: "charged is not charging", output: "Now drawing from 'AC Power'\n -InternalBattery-0 (id=123)\t100%; charged; 0:00 remaining present: true\n", charge: 100},
		{name: "desktop without battery", output: "Now drawing from 'AC Power'\n", noBattery: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			charge, charging, err := parsePMSetBattery([]byte(tt.output))
			if tt.noBattery {
				if !errors.Is(err, errNoBattery) {
					t.Fatalf("error = %v, want errNoBattery", err)
				}
				return
			}
			if err != nil || charge != tt.charge || charging != tt.charging {
				t.Fatalf("parsePMSetBattery() = %d, %t, %v", charge, charging, err)
			}
		})
	}
}
