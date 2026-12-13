package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

var pairCmd = &cli.Command{

	Name:  "pair",
	Usage: "Initiate pairing or accept incoming requests",
	Description: `With a device ID: send a pair request to that device (or accept if they already requested).

Without a device ID: enter listen mode to receive and verify incoming pairing requests.

With --advertise-only: make this machine discoverable and wait, accepting nothing. For clients that cannot prompt.`,
	ArgsUsage: "[device-id]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "yes",
			Aliases: []string{"y"},
			Usage:   "Automatically accept incoming requests without confirmation (headless mode)",
		},
		&cli.StringFlag{
			Name:  "expected-fingerprint",
			Usage: "Only accept a candidate whose TLS cert fingerprint matches (hex, colons optional)",
		},
		&cli.BoolFlag{
			Name:  "known-only",
			Usage: "Only accept candidates already recorded in the known-devices file",
		},
		&cli.BoolFlag{
			Name:  "advertise-only",
			Usage: "Make the daemon discoverable for pairing, then wait. Accepts nothing (headless mode)",
		},
		&cli.StringFlag{
			Name:  "bluetooth",
			Usage: "connect to this Bluetooth address, then send the pair request to the peer that answers",
		},
		&cli.BoolFlag{
			Name:  "json",
			Usage: "With --advertise-only: print a machine-readable line when advertising starts",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}

		if cmd.Bool("advertise-only") {
			if strings.TrimSpace(cmd.String("bluetooth")) != "" {
				return fmt.Errorf("--bluetooth cannot be combined with --advertise-only")
			}
			if err := checkAdvertiseOnly(cmd); err != nil {
				return err
			}
			return advertiseOnly(cmd, cl)
		}

		if btAddr := strings.TrimSpace(cmd.String("bluetooth")); btAddr != "" {
			if cmd.NArg() > 0 {
				return fmt.Errorf("use either a device ID or --bluetooth, not both")
			}
			deviceID, err := cl.ConnectBluetoothResult(btAddr)
			if err != nil {
				return err
			}
			if deviceID == "" {
				return fmt.Errorf("bluetooth connected but the peer device ID was not reported")
			}
			return pairDevice(cl, deviceID)
		}

		if cmd.NArg() >= 1 {
			return pairDevice(cl, cmd.Args().First())
		}

		fmt.Println("Listening for pair requests… (Ctrl+C to cancel)")

		if cmd.Bool("yes") && cmd.String("expected-fingerprint") == "" && !cmd.Bool("known-only") {
			fmt.Fprintln(os.Stderr, "WARNING: auto-accepting pairing requests from ANY device on the local network.")
			fmt.Fprintln(os.Stderr, "Use --expected-fingerprint or --known-only to restrict which device may pair.")
		}

		// Snapshot of previously seen devices for --known-only. A stranger
		// that was never recorded in the state file is never auto-accepted.
		var known map[string]bool
		if cmd.Bool("known-only") {
			known = loadKnownDeviceIDs(cmd)
		}

		if err := cl.BroadcastStart(); err != nil {
			return fmt.Errorf("failed to start broadcast: %w", err)
		}
		palette := termcolor.For(os.Stdout)

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		defer func() {
			signal.Stop(sigCh)
			_ = cl.BroadcastStop()
		}()

		type listenResult struct {
			result *ipc.PairListenResult
			err    error
		}

		// Keep waiting past the daemon's 60s pair_listen timeout so a slow
		// phone-side accept doesn't force a restart. Ctrl+C cancels.
		for {
			resultCh := make(chan listenResult, 1)
			go func() {
				r, err := cl.PairListen()
				resultCh <- listenResult{r, err}
			}()

			select {
			case <-sigCh:
				fmt.Println("\nCancelled")
				return nil
			case <-ctx.Done():
				return nil
			case r := <-resultCh:
				if r.err != nil {
					if errors.Is(r.err, client.ErrTimeout) {
						fmt.Println("No pair requests yet, still listening… (Ctrl+C to cancel)")
						continue
					}
					return r.err
				}

				fmt.Printf("\nIncoming pair request from:\n")
				fmt.Printf("  Device: %s (%s)\n", protocol.DisplayName(r.result.DeviceName), r.result.DeviceID)
				if r.result.VerificationKey != "" {
					fmt.Printf("  Verification code: %s\n", r.result.VerificationKey)
				}

				if cmd.Bool("yes") {
					if err := checkPairCandidate(cmd.String("expected-fingerprint"), cmd.Bool("known-only"), r.result, known); err != nil {
						fmt.Print(formatRefusingCandidateLine(palette, err))
						_ = cl.Unpair(r.result.DeviceID)
						fmt.Println("Still listening… (Ctrl+C to cancel)")
						continue
					}
					if _, err := cl.Pair(r.result.DeviceID); err != nil {
						return fmt.Errorf("failed to accept pairing: %w", err)
					}
					fmt.Print(formatPairedWithLine(palette, r.result.DeviceName, r.result.DeviceID))
					return nil
				}

				fmt.Print("\nAccept pairing? [y/N]: ")
				var response string
				fmt.Scanln(&response)

				response = strings.TrimSpace(strings.ToLower(response))
				if response == "y" || response == "yes" {
					if err := checkPairCandidate(cmd.String("expected-fingerprint"), cmd.Bool("known-only"), r.result, known); err != nil {
						fmt.Print(formatRefusingCandidateLine(palette, err))
						_ = cl.Unpair(r.result.DeviceID)
						return nil
					}
					if _, err := cl.Pair(r.result.DeviceID); err != nil {
						return fmt.Errorf("failed to accept pairing: %w", err)
					}
					fmt.Print(formatPairedWithLine(palette, r.result.DeviceName, r.result.DeviceID))
					return nil
				}

				fmt.Print(formatRejectedPairingLine(palette))
				_ = cl.Unpair(r.result.DeviceID)
				return nil
			}
		}
	},
}

// formatPairedWithLine colors only "Paired" so the device name and ID stay copy-clean.
func formatPairedWithLine(palette termcolor.Palette, name, id string) string {
	return fmt.Sprintf("%s with %s (%s)\n", palette.Paint(termcolor.StyleGreen, "Paired"), protocol.DisplayName(name), id)
}

// formatRefusingCandidateLine colors only "Refusing" so the refusal reason stays plain.
func formatRefusingCandidateLine(palette termcolor.Palette, err error) string {
	return fmt.Sprintf("%s candidate: %s\n", palette.Paint(termcolor.StyleRed, "Refusing"), err)
}

// formatRejectedPairingLine colors only "Rejected" on the refusal line.
func formatRejectedPairingLine(palette termcolor.Palette) string {
	return fmt.Sprintf("%s pairing request\n", palette.Paint(termcolor.StyleRed, "Rejected"))
}

// pairDevice sends a pair request to an already-known device and reports the
// verification code when the peer supplies one.
func pairDevice(cl *client.Client, targetID string) error {
	verificationKey, err := cl.Pair(targetID)
	if err != nil {
		return err
	}
	fmt.Printf("Pair request sent / accepted for %s\n", targetID)
	if verificationKey != "" {
		fmt.Printf("Verification code: %s\n", verificationKey)
		fmt.Println("Compare it with the code shown on the device. If they differ, cancel and unpair.")
	}
	return nil
}

// checkAdvertiseOnly rejects flag combinations that contradict the mode's
// one guarantee: it never accepts, so --yes and device IDs are refused.
func checkAdvertiseOnly(cmd *cli.Command) error {
	if cmd.NArg() >= 1 {
		return fmt.Errorf("pair: --advertise-only takes no device ID")
	}
	if cmd.Bool("yes") {
		return fmt.Errorf("pair: --advertise-only never accepts, so it cannot be combined with --yes")
	}
	return nil
}

// advertiseOnly makes the daemon discoverable, then blocks without ever
// accepting anything. It exists for clients that cannot drive a prompt.
func advertiseOnly(cmd *cli.Command, cl *client.Client) error {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	stop := make(chan struct{})
	go func() {
		<-sigCh
		close(stop)
	}()

	return advertiseUntil(cmd, cl, stop)
}

// advertiseUntil is advertiseOnly with the stop condition injected, so tests do
// not have to signal the test binary itself.
func advertiseUntil(cmd *cli.Command, cl *client.Client, stop <-chan struct{}) error {
	if err := cl.BroadcastStart(); err != nil {
		return fmt.Errorf("failed to start broadcast: %w", err)
	}
	// BroadcastStop also drops the discovery connections that never led
	// to pairing, so an interrupted run leaves no strangers behind.
	defer func() { _ = cl.BroadcastStop() }()

	// A supervising client needs to know when the daemon is actually
	// discoverable, not merely that the process launched.
	if cmd.Bool("json") {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"advertising": true})
	} else {
		fmt.Println("Advertising for pairing requests. Nothing will be accepted; Ctrl+C to stop.")
	}

	<-stop

	if cmd.Bool("json") {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"advertising": false})
	} else {
		fmt.Println("\nStopped advertising")
	}
	return nil
}

var unpairCmd = &cli.Command{

	Name:      "unpair",
	Usage:     "Revoke trust and unpair from a device",
	ArgsUsage: "<device-id>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if cmd.NArg() < 1 {
			return fmt.Errorf("missing device ID")
		}
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}
		if err := cl.Unpair(cmd.Args().First()); err != nil {
			return err
		}
		fmt.Println("Unpaired successfully")
		return nil
	},
}

// normalizeFingerprint strips separators and lowercases a hex fingerprint so
// user-supplied values (aa:bb:.., AA BB ..) compare against daemon hex.
func normalizeFingerprint(fp string) string {
	fp = strings.ReplaceAll(fp, ":", "")
	fp = strings.ReplaceAll(fp, " ", "")
	return strings.ToLower(fp)
}

// loadKnownDeviceIDs returns the set of device IDs recorded in the daemon's
// persisted state file for the selected config. Missing or unreadable
// state means nothing is known.
func loadKnownDeviceIDs(cmd *cli.Command) map[string]bool {
	known := make(map[string]bool)
	cfg, err := loadConfig(cmd)
	if err != nil {
		return known
	}
	infos, err := device.LoadDevices(cfg.StatePath())
	if err != nil {
		return known
	}
	for _, info := range infos {
		known[info.ID] = true
	}
	return known
}

// checkPairCandidate enforces --expected-fingerprint/--known-only, failing
// closed: a candidate without a reported fingerprint never satisfies one.
func checkPairCandidate(expectedFP string, knownOnly bool, result *ipc.PairListenResult, known map[string]bool) error {
	if expectedFP != "" {
		if got := normalizeFingerprint(result.Fingerprint); got == "" || got != normalizeFingerprint(expectedFP) {
			return fmt.Errorf("candidate fingerprint does not match --expected-fingerprint")
		}
	}
	if knownOnly && !known[result.DeviceID] {
		return fmt.Errorf("candidate %s is not in the known-devices file (--known-only)", result.DeviceID)
	}
	return nil
}
