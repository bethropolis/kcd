//go:build darwin

package battery

import (
	"context"
	"fmt"
	"time"

	"github.com/bethropolis/kcd/internal/sysexec"
)

func readLocalBattery() (int, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := sysexec.Output(ctx, "pmset", "-g", "batt")
	if err != nil {
		return 0, false, fmt.Errorf("battery: read pmset state: %w", err)
	}
	return parsePMSetBattery(out)
}
