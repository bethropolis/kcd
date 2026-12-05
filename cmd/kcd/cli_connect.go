package main

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/urfave/cli/v3"
)

var connectCmd = &cli.Command{
	Name:      "connect",
	Usage:     "Manually connect to a device by IP or Bluetooth address",
	ArgsUsage: "<ip-or-bluetooth-address>",
	Description: `A MAC address selects the Bluetooth transport; an IP address
selects LAN. Use --bluetooth to force a MAC-shaped value that could also parse
as an address. The daemon prefers LAN when both transports are available.`,
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "bluetooth",
			Usage: "connect to a known BlueZ device MAC address",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		ip, btAddr, err := parseConnectTarget(cmd.Args().Slice(), cmd.String("bluetooth"))
		if err != nil {
			return err
		}
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}
		if btAddr != "" {
			deviceID, err := cl.ConnectBluetoothResult(btAddr)
			if err != nil {
				return err
			}
			if deviceID != "" {
				fmt.Printf("Bluetooth connected to %s (%s).\n", btAddr, deviceID)
			} else {
				fmt.Printf("Bluetooth connected to %s.\n", btAddr)
			}
			return nil
		}
		if err := cl.Connect(ip); err != nil {
			return err
		}
		fmt.Println("Connection request sent to daemon.")
		return nil
	},
}

// parseConnectTarget resolves the positional argument and --bluetooth into
// exactly one transport target.
func parseConnectTarget(args []string, bluetoothFlag string) (ip, bt string, err error) {
	bt = strings.TrimSpace(bluetoothFlag)
	if bt != "" {
		if len(args) > 0 {
			return "", "", fmt.Errorf("use either an IP address or --bluetooth, not both")
		}
		if _, err := bluetooth.NormalizeAddress(bt); err != nil {
			return "", "", err
		}
		return "", bt, nil
	}
	if len(args) != 1 {
		return "", "", fmt.Errorf("missing IP or Bluetooth address")
	}
	target := strings.TrimSpace(args[0])
	if _, err := bluetooth.NormalizeAddress(target); err == nil {
		return "", target, nil
	}
	if net.ParseIP(target) == nil {
		return "", "", fmt.Errorf("invalid IP or Bluetooth address %q", target)
	}
	return target, "", nil
}
