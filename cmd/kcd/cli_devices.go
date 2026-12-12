package main

import (
	"context"
	"fmt"
	"os"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
	"github.com/urfave/cli/v3"
)

var devicesCmd = &cli.Command{

	Name:  "devices",
	Usage: "List known devices",
	Flags: []cli.Flag{
		jsonFlag,
		&cli.BoolFlag{
			Name:    "watch",
			Aliases: []string{"w"},
			Usage:   "Stream device changes in real time",
		},
		&cli.BoolFlag{
			Name:  "connected",
			Usage: "Only show paired devices that are currently connected",
		},
		&cli.BoolFlag{
			Name:  "paired",
			Usage: "Only show paired devices (including offline ones)",
		},
		&cli.BoolFlag{
			Name:  "bluetooth",
			Usage: "Only show devices whose last successful transport was Bluetooth",
		},
		&cli.BoolFlag{
			Name:  "os-bonds",
			Usage: "List the OS Bluetooth bonds and transport state instead of KCD devices",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}
		if cmd.Bool("os-bonds") {
			if cmd.Bool("watch") {
				return fmt.Errorf("--os-bonds cannot be combined with --watch")
			}
			status, err := cl.BluetoothStatus()
			if err != nil {
				return err
			}
			return renderBluetoothList(os.Stdout, status, cmd.Bool("json"))
		}
		if cmd.Bool("watch") {
			return watchDevices(ctx, cl, cmd.Bool("paired"), cmd.Bool("connected"), cmd.Bool("bluetooth"))
		}
		devices, err := cl.Devices()
		if err != nil {
			return err
		}
		devices = filterDevices(devices, cmd.Bool("paired"), cmd.Bool("connected"), cmd.Bool("bluetooth"))
		if cmd.Bool("json") {
			return printJSON(os.Stdout, devices)
		}
		printDeviceTable(devices)
		return nil
	},
}

// filterDevices applies --paired, --connected, and --bluetooth. Paired and
// connected filters intentionally hide unpaired strangers; the Bluetooth
// filter keeps paired and unpaired devices because an in-flight pairing also
// needs to be visible.
func filterDevices(devices []device.DeviceInfo, pairedOnly, connectedOnly, bluetoothOnly bool) []device.DeviceInfo {
	if !pairedOnly && !connectedOnly && !bluetoothOnly {
		return devices
	}
	filtered := make([]device.DeviceInfo, 0, len(devices))
	for _, d := range devices {
		if bluetoothOnly && d.Transport != string(transport.KindBluetooth) {
			continue
		}
		if pairedOnly || connectedOnly {
			if d.State != device.StatePaired {
				continue
			}
		}
		if connectedOnly && !d.Connected {
			continue
		}
		filtered = append(filtered, d)
	}
	return filtered
}

func printDeviceTable(devices []device.DeviceInfo) {
	if len(devices) == 0 {
		fmt.Println("No devices found.")
		return
	}
	fmt.Printf("%-36s %-20s %-8s %-10s %-10s %-10s %s\n", "DEVICE ID", "NAME", "TYPE", "STATE", "CONNECTED", "TRANSPORT", "ADDRESS")
	fmt.Println("------------------------------------------------------------------------------------------------------------------------------")
	for _, d := range devices {
		fmt.Printf("%-36s %-20s %-8s %-10s %-10v %-10s %s\n",
			d.ID, protocol.DisplayName(d.Name), d.Type, d.State, d.Connected,
			orDash(d.Transport), deviceAddress(d))
	}
}

// deviceAddress returns the last known dial target: Bluetooth addresses use a
// bt: prefix so they cannot be mistaken for an IPv6 literal.
func deviceAddress(d device.DeviceInfo) string {
	if d.Transport == string(transport.KindBluetooth) && d.BluetoothAddress != "" {
		return "bt:" + d.BluetoothAddress
	}
	if d.LastIP == "" {
		if d.BluetoothAddress != "" {
			return "bt:" + d.BluetoothAddress
		}
		return "—"
	}
	if d.LastPort > 0 {
		return fmt.Sprintf("%s:%d", d.LastIP, d.LastPort)
	}
	return d.LastIP
}
