package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

// resolvedDevice is the device to act on, with its display name when known
// so confirmations can name the recipient instead of only its ID.
type resolvedDevice struct {
	ID   string
	Name string
}

// resolveDeviceID returns the ID of the device to act on.
func resolveDeviceID(cmd *cli.Command, cl *client.Client) (string, error) {
	resolved, err := resolveDevice(cmd, cl)
	if err != nil {
		return "", err
	}
	return resolved.ID, nil
}

// resolveDevice returns the device to act on: the explicit argument matched
// by exact ID, unique ID prefix, or unique name; otherwise the sole paired
// connected device, or a picker/error naming the candidates.
func resolveDevice(cmd *cli.Command, cl *client.Client) (resolvedDevice, error) {
	interactive := isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout)
	return resolveDeviceWithIO(cmd, cl, os.Stdin, os.Stderr, interactive)
}

// isTerminalFile reports whether f is a terminal, using the stdlib character
// device signal so no extra dependency is needed.
func isTerminalFile(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// resolveDeviceWithIO is resolveDevice with the picker input and output
// injected, so tests can drive the picker without a real terminal.
func resolveDeviceWithIO(cmd *cli.Command, cl *client.Client, stdin io.Reader, stderr io.Writer, interactive bool) (resolvedDevice, error) {
	if cmd.NArg() >= 1 {
		return resolveExplicitDevice(cmd.Args().First(), cl)
	}
	return resolveConnectedDevice(cl, stdin, stderr, interactive)
}

func resolveExplicitDevice(arg string, cl *client.Client) (resolvedDevice, error) {
	// A plausible full device ID needs no lookup: the action that follows
	// surfaces any daemon error itself, and the name (when known) comes
	// from the action's own reply where it has one (clipboard_push).
	if protocol.ValidDeviceID(arg) {
		return resolvedDevice{ID: arg}, nil
	}

	devs, err := cl.Devices()
	if err != nil {
		return resolvedDevice{}, err
	}

	for _, d := range devs {
		if d.State == device.StatePaired && d.ID == arg {
			return resolvedDevice{ID: d.ID, Name: d.Name}, nil
		}
	}

	if len(arg) >= 6 {
		var matches []device.DeviceInfo
		for _, d := range devs {
			if d.State == device.StatePaired && strings.HasPrefix(d.ID, arg) {
				matches = append(matches, d)
			}
		}
		switch {
		case len(matches) == 1:
			return resolvedDevice{ID: matches[0].ID, Name: matches[0].Name}, nil
		case len(matches) > 1:
			return resolvedDevice{}, fmt.Errorf("multiple devices match %q: %s", arg, formatDeviceCandidates(matches))
		}
	}

	var matches []device.DeviceInfo
	for _, d := range devs {
		if d.State == device.StatePaired && strings.EqualFold(d.Name, arg) {
			matches = append(matches, d)
		}
	}
	switch {
	case len(matches) == 1:
		return resolvedDevice{ID: matches[0].ID, Name: matches[0].Name}, nil
	case len(matches) > 1:
		return resolvedDevice{}, fmt.Errorf("multiple devices match %q: %s", arg, formatDeviceCandidates(matches))
	}

	return resolvedDevice{}, fmt.Errorf("no device matches %q", arg)
}

func resolveConnectedDevice(cl *client.Client, stdin io.Reader, stderr io.Writer, interactive bool) (resolvedDevice, error) {
	devs, err := cl.Devices()
	if err != nil {
		return resolvedDevice{}, err
	}

	var candidates []device.DeviceInfo
	for _, d := range devs {
		if d.Connected && d.State == device.StatePaired {
			candidates = append(candidates, d)
		}
	}
	switch len(candidates) {
	case 0:
		return resolvedDevice{}, fmt.Errorf("no paired connected devices found — pass a device ID")
	case 1:
		return resolvedDevice{ID: candidates[0].ID, Name: candidates[0].Name}, nil
	}

	sortDeviceCandidates(candidates)
	if !interactive {
		return resolvedDevice{}, fmt.Errorf("multiple devices connected (%s) — pass a device ID", formatDeviceCandidates(candidates))
	}
	return pickDevice(candidates, stdin, stderr)
}

// pickDevice prints the numbered candidates to stderr and reads a 1-based
// choice from stdin.
func pickDevice(candidates []device.DeviceInfo, stdin io.Reader, stderr io.Writer) (resolvedDevice, error) {
	parts := make([]string, len(candidates))
	for i, d := range candidates {
		label := d.Name
		if label == "" {
			label = d.ID
		}
		parts[i] = fmt.Sprintf("%d) %s", i+1, label)
	}
	fmt.Fprintln(stderr, strings.Join(parts, "  "))

	line, _ := bufio.NewReader(stdin).ReadString('\n')
	choice := strings.TrimSpace(line)
	n, err := strconv.Atoi(choice)
	if err != nil || n < 1 || n > len(candidates) {
		return resolvedDevice{}, fmt.Errorf("invalid device choice %q: enter a number between 1 and %d", choice, len(candidates))
	}
	d := candidates[n-1]
	return resolvedDevice{ID: d.ID, Name: d.Name}, nil
}

func sortDeviceCandidates(devs []device.DeviceInfo) {
	sort.Slice(devs, func(i, j int) bool {
		if devs[i].Name != devs[j].Name {
			return devs[i].Name < devs[j].Name
		}
		return devs[i].ID < devs[j].ID
	})
}

func formatDeviceCandidates(devs []device.DeviceInfo) string {
	sorted := append([]device.DeviceInfo(nil), devs...)
	sortDeviceCandidates(sorted)
	parts := make([]string, len(sorted))
	for i, d := range sorted {
		parts[i] = deviceLabel(d)
	}
	return strings.Join(parts, ", ")
}

// deviceLabel renders a candidate as "name (id)", or just the ID when the
// device has no name.
func deviceLabel(d device.DeviceInfo) string {
	if d.Name == "" {
		return d.ID
	}
	return fmt.Sprintf("%s (%s)", d.Name, d.ID)
}

// deviceActionCmd generates a standardized command for actions targeting a single device.
func deviceActionCmd(name, usage, okMsg string, fn func(*client.Client, string) error) *cli.Command {
	return &cli.Command{
		Name:      name,
		Usage:     usage,
		ArgsUsage: "[device]",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			cl, err := getClient(cmd)
			if err != nil {
				return err
			}
			resolved, err := resolveDevice(cmd, cl)
			if err != nil {
				return err
			}
			if err := fn(cl, resolved.ID); err != nil {
				return err
			}
			if okMsg != "" {
				msg := okMsg
				if resolved.Name != "" {
					msg = okMsg + " to " + resolved.Name
				}
				fmt.Println(msg)
			}
			return nil
		},
	}
}

var jsonFlag = &cli.BoolFlag{
	Name:  "json",
	Usage: "Output as JSON",
}

func printJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}
