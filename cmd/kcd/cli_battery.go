package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

// lowBatteryCharge is the protocol's low threshold, so the CLI flags the same level the peer reports.
const lowBatteryCharge = 15

var batteryCmd = &cli.Command{
	Name:      "battery",
	Usage:     "Fetch battery level and charging status",
	ArgsUsage: "[device-id]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  "json",
			Usage: "Output raw JSON",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}
		return runBattery(cmd, cl)
	},
}

func runBattery(cmd *cli.Command, cl *client.Client) error {
	deviceID, err := resolveDeviceID(cmd, cl)
	if err != nil {
		return err
	}
	charge, charging, err := cl.Battery(deviceID)
	if err != nil {
		return err
	}
	if cmd.Bool("json") {
		// The resolved ID, not the raw positional, which is empty when
		// the device was auto-selected.
		out, _ := json.Marshal(map[string]interface{}{
			"deviceId": deviceID,
			"charge":   charge,
			"charging": charging,
		})
		fmt.Println(string(out))
		return nil
	}
	fmt.Print(formatBatteryLine(termcolor.For(os.Stdout), charge, charging))
	return nil
}

// formatBatteryLine colors only the percentage token, and only at or below the low threshold.
func formatBatteryLine(palette termcolor.Palette, charge int, charging bool) string {
	state := "discharging"
	if charging {
		state = "charging"
	}
	chargeText := fmt.Sprintf("%d%%", charge)
	if charge <= lowBatteryCharge {
		chargeText = palette.Paint(termcolor.StyleYellow, chargeText)
	}
	return fmt.Sprintf("Battery: %s (%s)\n", chargeText, state)
}
