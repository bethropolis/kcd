package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/urfave/cli/v3"
)

var bluetoothCmd = &cli.Command{
	Name:  "bluetooth",
	Usage: "Inspect the OS Bluetooth transport",
	Commands: []*cli.Command{
		{
			Name:    "list",
			Aliases: []string{"status"},
			Usage:   "List OS-bonded Bluetooth devices",
			Flags:   []cli.Flag{jsonFlag},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				status, err := cl.BluetoothStatus()
				if err != nil {
					return err
				}
				return renderBluetoothList(os.Stdout, status, cmd.Bool("json"))
			},
		},
	},
}

// renderBluetoothList prints the daemon snapshot. Disabled and unavailable
// transports get an explicit message so they cannot look like an empty bond
// list.
func renderBluetoothList(w io.Writer, status *ipc.BluetoothStatusResponse, asJSON bool) error {
	if asJSON {
		return printJSON(w, status)
	}
	if !status.Enabled {
		fmt.Fprintln(w, "Bluetooth is disabled in config. Set [bluetooth] enabled = true and restart the daemon.")
		return nil
	}
	if !status.Available && len(status.Devices) == 0 {
		note := status.Note
		if note == "" {
			note = "Bluetooth transport is unavailable; LAN remains active"
		}
		fmt.Fprintln(w, note+".")
		renderLastDialError(w, status)
		return nil
	}
	if len(status.Devices) == 0 {
		fmt.Fprintln(w, "No paired OS Bluetooth devices found.")
		fmt.Fprintln(w, "Bond the phone in the OS first (bluetoothctl on Linux, System Settings on macOS).")
		renderLastDialError(w, status)
		return nil
	}
	if status.Note != "" {
		fmt.Fprintf(w, "Note: %s.\n\n", status.Note)
	}
	renderLastDialError(w, status)
	// The link-owned column appears only when a device reports it, so output
	// for backends that never track link ownership stays unchanged.
	showLinkOwned := false
	for _, device := range status.Devices {
		if device.LinkOwned {
			showLinkOwned = true
			break
		}
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if showLinkOwned {
		fmt.Fprintln(tw, "ADDRESS\tNAME\tPAIRED\tCONNECTED\tLINK-OWNED")
		for _, device := range status.Devices {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
				device.Address, orDash(device.Name), yesNo(device.Paired), yesNo(device.Connected), yesNo(device.LinkOwned))
		}
		return tw.Flush()
	}
	fmt.Fprintln(tw, "ADDRESS\tNAME\tPAIRED\tCONNECTED")
	for _, device := range status.Devices {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
			device.Address, orDash(device.Name), yesNo(device.Paired), yesNo(device.Connected))
	}
	return tw.Flush()
}

// renderLastDialError prints the optional dial-failure class only when the
// daemon reported one, keeping output stable for older daemons and backends.
func renderLastDialError(w io.Writer, status *ipc.BluetoothStatusResponse) {
	if status.LastDialError != "" {
		fmt.Fprintf(w, "Last dial error: %s\n", status.LastDialError)
	}
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}
