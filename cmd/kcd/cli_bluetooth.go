package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/urfave/cli/v3"
)

var bluetoothCmd = &cli.Command{
	Name:  "bluetooth",
	Usage: "Discover, pair, and connect Bluetooth devices",
	Description: `Bluetooth commands use BlueZ. Scan and OS-level pairing talk to the
system D-Bus directly; connect asks the running daemon to open the KDE Connect
transport. KDE Connect pairing is still performed with ` + "`kcd pair <device-id>`" + `.`,
	Commands: []*cli.Command{
		bluetoothScanCmd,
		bluetoothPairCmd,
		bluetoothConnectCmd,
	},
}

var bluetoothScanCmd = &cli.Command{
	Name:      "scan",
	Usage:     "Discover nearby Bluetooth devices",
	ArgsUsage: " ",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "adapter",
			Usage: "BlueZ adapter name or object path (default: configured or first powered adapter)",
		},
		&cli.DurationFlag{
			Name:  "timeout",
			Value: 10 * time.Second,
			Usage: "How long to scan",
		},
		&cli.BoolFlag{
			Name:  "kcd",
			Usage: "Only show devices advertising the KDE Connect Bluetooth service",
		},
		jsonFlag,
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		cfg, err := loadConfig(cmd)
		if err != nil {
			return err
		}
		timeout := cmd.Duration("timeout")
		if timeout <= 0 {
			return fmt.Errorf("scan timeout must be positive")
		}
		adapter := strings.TrimSpace(cmd.String("adapter"))
		if adapter == "" {
			adapter = cfg.Bluetooth.Adapter
		}
		scanCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		fmt.Fprintln(os.Stderr, "Scanning for Bluetooth devices…")
		devices, err := bluetooth.Scan(scanCtx, adapter, timeout)
		if err != nil {
			return err
		}
		if cmd.Bool("kcd") {
			devices = filterKCDDevices(devices)
		}
		if cmd.Bool("json") {
			return printJSON(os.Stdout, devices)
		}
		writeScanTable(os.Stdout, devices)
		return nil
	},
}

var bluetoothPairCmd = &cli.Command{
	Name:      "pair",
	Usage:     "Pair and bond a Bluetooth device at the OS level",
	ArgsUsage: "<address>",
	Description: `Pairing uses a temporary interactive BlueZ agent. After it succeeds,
connect the KDE Connect transport and complete app-level pairing:

  kcd bluetooth connect <address>
  kcd devices
  kcd pair <device-id>`,
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "adapter",
			Usage: "BlueZ adapter name or object path (default: configured or first powered adapter)",
		},
		&cli.DurationFlag{
			Name:  "timeout",
			Value: 2 * time.Minute,
			Usage: "Maximum time to wait for pairing",
		},
		&cli.BoolFlag{
			Name:  "trust",
			Usage: "Mark the device Trusted after pairing",
		},
		jsonFlag,
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if cmd.NArg() < 1 {
			return fmt.Errorf("missing Bluetooth address")
		}
		address := strings.TrimSpace(cmd.Args().First())
		cfg, err := loadConfig(cmd)
		if err != nil {
			return err
		}
		adapter := strings.TrimSpace(cmd.String("adapter"))
		if adapter == "" {
			adapter = cfg.Bluetooth.Adapter
		}
		if cmd.Duration("timeout") <= 0 {
			return fmt.Errorf("pair timeout must be positive")
		}
		pairCtx, cancel := context.WithTimeout(ctx, cmd.Duration("timeout"))
		defer cancel()
		pairCtx, stop := signal.NotifyContext(pairCtx, os.Interrupt, syscall.SIGTERM)
		defer stop()

		fmt.Fprintf(os.Stderr, "Pairing with %s…\n", address)
		prompter := &terminalPairPrompter{reader: bufio.NewReader(os.Stdin)}
		result, err := bluetooth.Pair(pairCtx, adapter, address, cmd.Bool("trust"), prompter)
		if err != nil {
			return err
		}
		if cmd.Bool("json") {
			return printJSON(os.Stdout, result)
		}
		fmt.Printf("Paired with %s (%s)\n", result.Name, result.Address)
		fmt.Printf("Next: kcd bluetooth connect %s\n", result.Address)
		fmt.Println("Then run `kcd devices` and `kcd pair <device-id>` for KDE Connect pairing.")
		return nil
	},
}

var bluetoothConnectCmd = &cli.Command{
	Name:      "connect",
	Usage:     "Open the KDE Connect Bluetooth transport to a known device",
	ArgsUsage: "<address>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if cmd.NArg() < 1 {
			return fmt.Errorf("missing Bluetooth address")
		}
		address := strings.TrimSpace(cmd.Args().First())
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}
		if err := cl.ConnectBluetooth(address); err != nil {
			return err
		}
		fmt.Printf("Bluetooth connected to %s.\n", address)
		fmt.Println("Check `kcd devices` for the paired identity.")
		return nil
	},
}

func filterKCDDevices(devices []bluetooth.DiscoveredDevice) []bluetooth.DiscoveredDevice {
	filtered := devices[:0]
	for _, device := range devices {
		if device.KCDCapable {
			filtered = append(filtered, device)
		}
	}
	return filtered
}

func writeScanTable(w io.Writer, devices []bluetooth.DiscoveredDevice) {
	if len(devices) == 0 {
		fmt.Fprintln(w, "No Bluetooth devices found.")
		return
	}
	fmt.Fprintf(w, "%-19s %-24s %-7s %-10s %-5s %s\n", "ADDRESS", "NAME", "PAIRED", "CONNECTED", "KCD", "RSSI")
	fmt.Fprintln(w, "----------------------------------------------------------------------------------------------")
	for _, device := range devices {
		rssi := "—"
		if device.RSSI != nil {
			rssi = strconv.FormatInt(int64(*device.RSSI), 10)
		}
		fmt.Fprintf(w, "%-19s %-24s %-7v %-10v %-5s %s\n",
			device.Address, truncateName(device.Name, 24), device.Paired,
			device.Connected, capabilityLabel(device), rssi)
	}
}

func capabilityLabel(device bluetooth.DiscoveredDevice) string {
	if device.KCDCapable {
		return "yes"
	}
	if device.ServicesResolved || len(device.UUIDs) > 0 {
		return "no"
	}
	return "?"
}

func truncateName(name string, limit int) string {
	runes := []rune(name)
	if len(runes) <= limit {
		return name
	}
	if limit <= 1 {
		return string(runes[:limit])
	}
	return string(runes[:limit-1]) + "…"
}

type terminalPairPrompter struct {
	mu     sync.Mutex
	reader *bufio.Reader
}

func (p *terminalPairPrompter) Confirm(deviceName string, passkey uint32) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if passkey != 0 {
		fmt.Printf("Confirm pairing with %s using passkey %06d? [y/N]: ", deviceName, passkey)
	} else {
		fmt.Printf("Confirm pairing with %s? [y/N]: ", deviceName)
	}
	line, err := p.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

func (p *terminalPairPrompter) RequestPIN(deviceName string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Printf("Enter PIN for %s: ", deviceName)
	line, err := p.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (p *terminalPairPrompter) RequestPasskey(deviceName string) (uint32, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Printf("Enter passkey for %s: ", deviceName)
	line, err := p.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return 0, err
	}
	return bluetooth.ParsePasskey(line)
}

func (p *terminalPairPrompter) Notify(message string) {
	fmt.Println(message)
}

// loadConfig loads and reports warnings for commands that need configuration
// but do not necessarily talk to the daemon.
func loadConfig(cmd *cli.Command) (*config.Config, error) {
	cfg, err := config.Load(configPathFor(cmd))
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	reportConfigWarnings(cfg)
	return cfg, nil
}
