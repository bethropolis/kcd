package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/daemon"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func getClient(cmd *cli.Command) (*client.Client, error) {
	cfg, err := loadConfig(cmd)
	if err != nil {
		return nil, err
	}
	return &client.Client{
		SocketPath:        cfg.SocketPath,
		Timeout:           5 * time.Second,
		PairListenTimeout: pairListenDeadline(config.Duration(cfg.Pairing.ListenTimeout)),
		SftpTimeout:       sftpCredentialDeadline(cfg.SFTP.CredentialsTimeoutSecs),
	}, nil
}

func configPathFor(cmd *cli.Command) string {
	if cmd.IsSet("config") {
		return cmd.String("config")
	}
	return config.DefaultConfigPath()
}

func reportConfigWarnings(cfg *config.Config) {
	for _, warning := range cfg.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
	}
}

// sftpCredentialDeadline outlasts the daemon's wait for credentials and
// kernel mount verification so failures report the phone or sshfs error, not a
// client socket timeout.
func sftpCredentialDeadline(seconds int) time.Duration {
	const overhead = 15 * time.Second
	const maxDuration = time.Duration(1<<63 - 1)
	if seconds <= 0 {
		seconds = 20
	}
	// Bound the seconds before converting: the config value could overflow
	// time.Duration into a negative deadline that times out instantly.
	const maxSeconds = int64(maxDuration/time.Second) - int64(overhead/time.Second)
	if int64(seconds) > maxSeconds {
		return maxDuration
	}
	return time.Duration(seconds)*time.Second + overhead
}

// pairListenDeadline adds response overhead without overflowing a duration.
func pairListenDeadline(timeout time.Duration) time.Duration {
	const maxDuration = time.Duration(1<<63 - 1)
	if timeout > maxDuration-10*time.Second {
		return maxDuration
	}
	return timeout + 10*time.Second
}

func main() {

	daemon.Version = version

	app := &cli.Command{
		Name:                  "kcd",
		Usage:                 "KDE Connect daemon and client",
		Version:               fmt.Sprintf("%s (commit %s, built %s)", version, commit, date),
		EnableShellCompletion: true,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "instance",
				Usage:   "Named isolated daemon instance",
				Sources: cli.EnvVars("KCD_INSTANCE"),
			},
			&cli.StringFlag{
				Name:    "config",
				Value:   config.DefaultConfigPath(),
				Usage:   "Path to config file",
				Sources: cli.EnvVars("KCD_CONFIG"),
			},
			&cli.StringFlag{
				Name:    "log-level",
				Usage:   "Log level (debug, info, warn, error, quiet)",
				Sources: cli.EnvVars("KCD_LOG_LEVEL"),
			},
		},
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			if instance := cmd.String("instance"); instance != "" {
				return ctx, os.Setenv("KCD_INSTANCE", instance)
			}
			return ctx, nil
		},
		Commands: []*cli.Command{
			configCmd,
			dbusCmd,
			{
				Name:  "version",
				Usage: "Show daemon and IPC capability information",
				Flags: []cli.Flag{&cli.BoolFlag{Name: "json", Usage: "Output capability JSON"}},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if !cmd.Bool("json") {
						fmt.Println(cmd.Root().Version)
						return nil
					}
					cfg, err := config.Load(configPathFor(cmd))
					if err != nil {
						return err
					}
					pluginState := map[string]bool{}
					for _, name := range []string{"Pair", "Battery", "Clipboard", "Notification", "Share", "RunCommand", "MPRIS", "Ping", "Telephony", "Connectivity", "Mousepad", "SFTP", "FindMyPhone", "LockDevice", "SystemVolume", "SMS", "Contacts", "Presenter", "FindThisDevice", "RemoteSystemVolume", "Digitizer"} {
						pluginState[name] = cfg.PluginEnabledForDevice("", name)
					}
					rootCmd := cmd.Root()
					commands := make([]string, 0, len(rootCmd.Commands))
					for _, command := range rootCmd.Commands {
						commands = append(commands, command.Name)
					}
					data, err := json.MarshalIndent(ipc.HelloResponse{
						APIVersion:    ipc.APIVersion,
						DaemonVersion: version,
						Commands:      commands,
						Events:        events.AllTypes(),
						OptInEvents:   []string{string(events.TypeSMSIncoming), string(events.TypeSMSAttachment)},
						Plugins:       pluginState,
						Features:      []string{"errorCodes", "keepAlive", "watchResume", "prompts", "config", "schemas"},
					}, "", "  ")
					if err != nil {
						return err
					}
					fmt.Println(string(data))
					return nil
				},
			},
			{

				Name:  "daemon",
				Usage: "Run the kcd daemon",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					configPath := configPathFor(cmd)
					cfg, err := config.Load(configPath)
					if err != nil {
						return fmt.Errorf("failed to load config: %w", err)
					}
					reportConfigWarnings(cfg)

					if logLevel := cmd.String("log-level"); logLevel != "" {
						cfg.LogLevel = logLevel
					}

					if err := cfg.EnsureDeviceID(configPath); err != nil {
						return fmt.Errorf("failed to ensure device ID: %w", err)
					}

					daemonCtx, cancel := context.WithCancel(ctx)
					defer cancel()

					stop := make(chan os.Signal, 1)
					signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
					go func() {
						select {
						case <-stop:
							cancel()
						case <-daemonCtx.Done():
						}
					}()

					return daemon.Run(daemonCtx, cfg)
				},
			},
			devicesCmd,
			bluetoothCmd,
			{

				Name:      "connect",
				Usage:     "Manually connect to a device by IP address or Bluetooth address",
				ArgsUsage: "[ip-address] [--bluetooth <address>]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "bluetooth", Usage: "connect to a known BlueZ device MAC address instead"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					bluetoothAddress := strings.TrimSpace(cmd.String("bluetooth"))
					if bluetoothAddress != "" && cmd.NArg() > 0 {
						return fmt.Errorf("use either an IP address or --bluetooth, not both")
					}
					if bluetoothAddress == "" && cmd.NArg() < 1 {
						return fmt.Errorf("missing IP address or --bluetooth <address>")
					}
					cl, err := getClient(cmd)
					if err != nil {
						return err
					}
					if bluetoothAddress != "" {
						if err := cl.ConnectBluetooth(bluetoothAddress); err != nil {
							return err
						}
						fmt.Printf("Bluetooth connected to %s.\n", bluetoothAddress)
						fmt.Println("Check `kcd devices` for the paired identity.")
						return nil
					}
					if err := cl.Connect(cmd.Args().First()); err != nil {
						return err
					}
					fmt.Println("Connection request sent to daemon.")
					return nil
				},
			},
			pairCmd,
			unpairCmd,
			pingCmd,
			batteryCmd,
			connectivityCmd,
			watchCmd,
			sftpCmd,
			replyCmd,
			dismissCmd,
			notifyCmd,
			callCmd,
			findmyphoneCmd,
			lockCmd,
			unlockCmd,
			shareCmd,
			clipboardCmd,
			runCmd,
			smsCmd,
			contactsCmd,
			mprisCmd,
			volumeCmd,
			doctorCmd,
			statusCmd,
		},
	}

	if err := app.Run(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
