package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

var bluetoothCmd = &cli.Command{
	Name:  "bluetooth",
	Usage: "Inspect and configure the OS Bluetooth transport",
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
		{
			Name:  "enable",
			Usage: "Enable the Bluetooth transport in config",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return setBluetoothTransport(cmd, true, os.Stdout)
			},
		},
		{
			Name:  "disable",
			Usage: "Disable the Bluetooth transport in config",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return setBluetoothTransport(cmd, false, os.Stdout)
			},
		},
	},
}

// configSetter is the one IPC operation bluetooth enable/disable needs, so the
// fallback path can be tested without a live socket.
type configSetter interface {
	ConfigSet(values map[string]any) error
}

func setBluetoothTransport(cmd *cli.Command, enabled bool, out io.Writer) error {
	configPath := configPathFor(cmd)
	cl, err := getClient(cmd)
	if err != nil {
		return err
	}
	return applyBluetoothSetting(cl, configPath, enabled, out)
}

// applyBluetoothSetting prefers the running daemon so its allowlist and drop-in
// layout stay authoritative. With no daemon reachable it writes the same kind
// of drop-in itself; validation reloads the whole config so a failed write
// cannot leave a partial override behind.
func applyBluetoothSetting(setter configSetter, configPath string, enabled bool, out io.Writer) error {
	state := "disabled"
	if enabled {
		state = "enabled"
	}
	if err := setter.ConfigSet(map[string]any{"bluetooth.enabled": enabled}); err == nil {
		fmt.Fprintf(out, "Bluetooth %s via the running daemon.\n", state)
		fmt.Fprintln(out, "Restart the daemon to apply the change.")
		return nil
	} else if !client.IsDaemonUnavailable(err) {
		return err
	}

	dropIn := filepath.Join(filepath.Dir(configPath), "kcd.toml.d", "90-bluetooth.toml")
	values := map[string]any{"bluetooth": map[string]any{"enabled": enabled}}
	if err := config.WriteAPIDropIn(dropIn, values); err != nil {
		return fmt.Errorf("bluetooth: write %s: %w", dropIn, err)
	}
	if _, err := config.Load(configPath); err != nil {
		if removeErr := os.Remove(dropIn); removeErr != nil && !os.IsNotExist(removeErr) {
			return fmt.Errorf("bluetooth: validate %s: %w (remove %s: %v)", configPath, err, dropIn, removeErr)
		}
		return fmt.Errorf("bluetooth: validate %s: %w", configPath, err)
	}
	fmt.Fprintf(out, "Bluetooth %s in %s (daemon not running).\n", state, dropIn)
	fmt.Fprintln(out, "Start the daemon to apply the change; restart it if it is already running.")
	return nil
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
		return nil
	}
	if len(status.Devices) == 0 {
		fmt.Fprintln(w, "No paired OS Bluetooth devices found.")
		fmt.Fprintln(w, "Bond the phone in the OS first (bluetoothctl on Linux, System Settings on macOS).")
		return nil
	}
	if status.Note != "" {
		fmt.Fprintf(w, "Note: %s.\n\n", status.Note)
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ADDRESS\tNAME\tPAIRED\tCONNECTED")
	for _, device := range status.Devices {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
			device.Address, orDash(device.Name), yesNo(device.Paired), yesNo(device.Connected))
	}
	return tw.Flush()
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}
