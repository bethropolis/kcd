package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/daemon"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/termcolor"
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
		SocketPath:              cfg.SocketPath,
		Timeout:                 5 * time.Second,
		PairListenTimeout:       pairListenDeadline(config.Duration(cfg.Pairing.ListenTimeout)),
		SftpTimeout:             sftpCredentialDeadline(cfg.SFTP.CredentialsTimeoutSecs),
		BluetoothConnectTimeout: bluetoothConnectDeadline(cfg),
	}, nil
}

// bluetoothConnectDeadline outlasts the daemon's BlueZ connect and identity
// handshake so a configured timeout is not cut short by the client default.
func bluetoothConnectDeadline(cfg *config.Config) time.Duration {
	const maxDuration = time.Duration(1<<63 - 1)
	const overhead = 5 * time.Second
	total := config.Duration(cfg.Bluetooth.ConnectTimeout)
	handshake := config.Duration(cfg.Network.HandshakeTimeout)
	if total > maxDuration-handshake {
		return maxDuration
	}
	total += handshake
	if total > maxDuration-overhead {
		return maxDuration
	}
	return total + overhead
}

func loadConfig(cmd *cli.Command) (*config.Config, error) {
	cfg, err := config.Load(configPathFor(cmd))
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	reportConfigWarnings(cfg)
	return cfg, nil
}

func configPathFor(cmd *cli.Command) string {
	if cmd.IsSet("config") {
		return cmd.String("config")
	}
	return config.DefaultConfigPath()
}

func reportConfigWarnings(cfg *config.Config) {
	palette := termcolor.For(os.Stderr)
	for _, warning := range cfg.Warnings {
		fmt.Fprintf(os.Stderr, "%s %s\n", palette.Paint(termcolor.StyleYellow, "warning:"), warning)
	}
}

// parseColorMode maps the --color flag value to a termcolor mode.
func parseColorMode(value string) (termcolor.Mode, error) {
	switch value {
	case "", "auto":
		return termcolor.ModeAuto, nil
	case "always":
		return termcolor.ModeAlways, nil
	case "never":
		return termcolor.ModeNever, nil
	default:
		return termcolor.ModeAuto, fmt.Errorf("invalid --color value %q: must be auto, always, or never", value)
	}
}

// prescanColorMode applies the last --color flag in args before help is
// printed. It is best-effort: the Before hook re-validates and sets the
// authoritative mode for real commands.
func prescanColorMode(args []string) {
	for i, arg := range args {
		var value string
		if v, ok := strings.CutPrefix(arg, "--color="); ok {
			value = v
		} else if arg == "--color" && i+1 < len(args) {
			value = args[i+1]
		} else {
			continue
		}
		if mode, err := parseColorMode(value); err == nil {
			termcolor.SetMode(mode)
		}
	}
}

// printCLIError reports a top-level command failure. The message text is
// identical with or without color; only red styling is added when enabled,
// so scripts stripping ANSI always see the same text.
func printCLIError(err error) {
	palette := termcolor.For(os.Stderr)
	if palette.Enabled() {
		fmt.Fprintln(os.Stderr, palette.Paint(termcolor.StyleRed, err.Error()))
		return
	}
	fmt.Fprintln(os.Stderr, err)
}

// sftpCredentialDeadline outlasts the daemon's wait for credentials and
// kernel mount verification so failures report the phone or mount error, not
// a client socket timeout.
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

// newRootCommand builds the CLI command tree.
func newRootCommand() *cli.Command {
	return &cli.Command{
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
			&cli.StringFlag{
				Name:  "color",
				Value: "auto",
				Usage: "Colored output (auto, always, never)",
			},
		},
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			mode, err := parseColorMode(cmd.String("color"))
			if err != nil {
				return nil, err
			}
			termcolor.SetMode(mode)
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
					// Prefer the running daemon's hello: it is the only
					// source that knows the real IPC command list and
					// registered plugins. The local-config fallback is
					// labelled on stderr and reports no commands rather
					// than inventing them from CLI command names.
					cl := client.New(cfg.SocketPath)
					cl.Timeout = 2 * time.Second
					if hello, herr := cl.Hello(); herr == nil {
						data, merr := json.MarshalIndent(hello, "", "  ")
						if merr != nil {
							return merr
						}
						fmt.Println(string(data))
						return nil
					}
					fmt.Fprintln(os.Stderr, termcolor.For(os.Stderr).Paint(termcolor.StyleYellow, "warning:")+" daemon unreachable, showing local configuration capabilities")
					pluginState := map[string]bool{}
					for _, name := range []string{"Pair", "Battery", "Clipboard", "Notification", "Share", "RunCommand", "MPRIS", "Ping", "Telephony", "Connectivity", "Mousepad", "SFTP", "FindMyPhone", "LockDevice", "SystemVolume", "SMS", "Contacts", "Presenter", "FindThisDevice", "RemoteSystemVolume", "Digitizer"} {
						pluginState[name] = cfg.PluginEnabledForDevice("", name)
					}
					if runtime.GOOS == "darwin" {
						pluginState["Digitizer"] = false // never registered on macOS
					}
					optInEvents := make([]string, 0, len(events.OptInOnly()))
					for _, ev := range events.OptInOnly() {
						optInEvents = append(optInEvents, string(ev))
					}
					data, err := json.MarshalIndent(ipc.HelloResponse{
						APIVersion:    ipc.APIVersion,
						DaemonVersion: version,
						Commands:      []string{},
						Events:        events.AllTypes(),
						OptInEvents:   optInEvents,
						Plugins:       pluginState,
						Features:      []string{"errorCodes", "keepAlive", "watchResume", "config", "schemas", "watchHandles"},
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
			connectCmd,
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

}

func main() {

	prescanColorMode(os.Args[1:])
	installColorHelp()
	daemon.Version = version

	app := newRootCommand()

	if err := app.Run(context.Background(), os.Args); err != nil {
		printCLIError(err)
		os.Exit(1)
	}
}
