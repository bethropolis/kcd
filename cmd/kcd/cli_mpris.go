package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

var actionFlags = []cli.Flag{
	&cli.StringFlag{Name: "device", Usage: "Target device ID"},
	&cli.StringFlag{Name: "player", Aliases: []string{"p"}, Usage: "Player name"},
}

// actionDeviceID returns the device for an mpris action: positional wins,
// --device is the fallback. (volume and seek take values positionally.)
func actionDeviceID(cmd *cli.Command) string {
	if cmd.NArg() >= 1 {
		return cmd.Args().First()
	}
	return cmd.String("device")
}

func actionCmd(action string) func(context.Context, *cli.Command) error {
	return func(ctx context.Context, cmd *cli.Command) error {
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}
		return cl.MprisAction(actionDeviceID(cmd), cmd.String("player"), action)
	}
}

// skipCmd builds next/previous, nudging with Play only when playing: some
// phones stop after a skip, but waking a paused player starts unasked audio.
func skipCmd(action string) func(context.Context, *cli.Command) error {
	return func(ctx context.Context, cmd *cli.Command) error {
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}
		deviceID := actionDeviceID(cmd)
		player := cmd.String("player")
		wasPlaying := remotePlayerPlaying(cl, deviceID, player)

		if err := cl.MprisAction(deviceID, player, action); err != nil {
			return err
		}
		if !wasPlaying {
			return nil
		}
		return cl.MprisAction(deviceID, player, "Play")
	}
}

// remotePlayerPlaying reports whether the player is playing (empty: the
// only/first). Unanswerable queries return true to preserve the nudge.
func remotePlayerPlaying(cl *client.Client, deviceID, player string) bool {
	remote, err := cl.MprisRemote()
	if err != nil {
		return true
	}
	for _, p := range remote.Players {
		if deviceID != "" && p.DeviceID != deviceID {
			continue
		}
		if player != "" && p.Player != player {
			continue
		}
		return p.IsPlaying
	}
	return true
}

var mprisCmd = &cli.Command{
	Name:  "mpris",
	Usage: "Media player control (remote devices)",
	Commands: []*cli.Command{
		{
			Name:  "list",
			Usage: "List active media players on remote devices",
			Flags: []cli.Flag{
				&cli.BoolFlag{
					Name:  "json",
					Usage: "Output as JSON",
				},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				remote, err := cl.MprisRemote()
				if err != nil {
					return fmt.Errorf("mpris: %w", err)
				}
				if cmd.Bool("json") {
					enc := json.NewEncoder(os.Stdout)
					enc.SetIndent("", "  ")
					return enc.Encode(remote.Players)
				}
				if len(remote.Players) == 0 {
					fmt.Println("No remote media players found")
					return nil
				}
				seen := make(map[string]struct{})
				for _, p := range remote.Players {
					if _, ok := seen[p.Player]; ok {
						continue
					}
					seen[p.Player] = struct{}{}
					state := "stopped"
					if p.IsPlaying {
						state = "playing"
					} else if p.PlaybackStatus == "Paused" {
						state = "paused"
					}
					if p.Stale {
						state += ", stale"
					}
					fmt.Printf("%s (%s) - %s\n", p.Player, state, p.Title)
				}
				return nil
			},
		},
		{
			Name:  "status",
			Usage: "Show currently playing media on remote devices",
			Flags: []cli.Flag{
				&cli.StringFlag{
					Name:  "device",
					Usage: "Target device ID",
				},
				&cli.BoolFlag{
					Name:  "json",
					Usage: "Output as JSON",
				},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				remote, err := cl.MprisRemote()
				if err != nil {
					return fmt.Errorf("mpris: %w", err)
				}
				if len(remote.Players) == 0 {
					fmt.Println("No remote media players found")
					return nil
				}
				deviceFilter := cmd.String("device")
				isJSON := cmd.Bool("json")

				if isJSON {
					if deviceFilter != "" {
						var filtered []interface{}
						for _, p := range remote.Players {
							if p.DeviceID == deviceFilter {
								filtered = append(filtered, p)
							}
						}
						enc := json.NewEncoder(os.Stdout)
						enc.SetIndent("", "  ")
						return enc.Encode(filtered)
					}
					enc := json.NewEncoder(os.Stdout)
					enc.SetIndent("", "  ")
					return enc.Encode(remote.Players)
				}

				for _, p := range remote.Players {
					if deviceFilter != "" && p.DeviceID != deviceFilter {
						continue
					}
					icon := "⏹"
					if p.IsPlaying {
						icon = "▶"
					} else if p.PlaybackStatus == "Paused" {
						icon = "⏸"
					}
					suffix := ""
					if p.Stale {
						suffix = " (stale)"
					}
					fmt.Printf("[%s] %s %s - %s%s\n", shortID(p.DeviceID), icon, p.Player, p.Title, suffix)
					if p.Artist != "" || p.Album != "" {
						fmt.Printf("  %s", p.Artist)
						if p.Album != "" {
							fmt.Printf(" — %s", p.Album)
						}
						fmt.Println()
					}
					fmt.Printf("  %s / %s  vol:%d%%\n", formatMs(p.Pos), formatMs(p.Length), p.Volume)
					fmt.Println()
				}
				return nil
			},
		},
		{
			Name:      "play",
			ArgsUsage: "[device-id]",
			Usage:     "Start playback on a remote device",
			Flags:     actionFlags,
			Action:    actionCmd("Play"),
		},
		{
			Name:      "pause",
			ArgsUsage: "[device-id]",
			Usage:     "Pause playback on a remote device",
			Flags:     actionFlags,
			Action:    actionCmd("Pause"),
		},
		{
			Name:      "toggle",
			ArgsUsage: "[device-id]",
			Usage:     "Toggle play/pause on a remote device",
			Flags:     actionFlags,
			Action:    actionCmd("PlayPause"),
		},
		{
			Name:      "next",
			ArgsUsage: "[device-id]",
			Usage:     "Skip to next track on a remote device (resumes playback if it was playing)",
			Flags:     actionFlags,
			Action:    skipCmd("Next"),
		},
		{
			Name:      "previous",
			ArgsUsage: "[device-id]",
			Aliases:   []string{"prev"},
			Usage:     "Go to previous track on a remote device (resumes playback if it was playing)",
			Flags:     actionFlags,
			Action:    skipCmd("Previous"),
		},
		{
			Name:      "stop",
			ArgsUsage: "[device-id]",
			Usage:     "Stop playback on a remote device",
			Flags:     actionFlags,
			Action:    actionCmd("Stop"),
		},
		{
			Name:      "volume",
			Usage:     "Set player volume (0-100)",
			ArgsUsage: "<volume>",
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "device", Usage: "Target device ID"},
				&cli.StringFlag{Name: "player", Aliases: []string{"p"}, Usage: "Player name"},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if cmd.Args().Len() < 1 {
					return fmt.Errorf("volume: missing volume argument (0-100)")
				}
				vol, err := strconv.Atoi(cmd.Args().First())
				if err != nil || vol < 0 || vol > 100 {
					return fmt.Errorf("volume: must be 0-100")
				}
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				return cl.MprisVolume(cmd.String("device"), cmd.String("player"), vol)
			},
		},
		{
			Name:  "seek",
			Usage: "Seek to position or by offset. Examples: +30s, -10s, 1m30s, 45 (seconds)",
			// So a backward seek reaches parseSeek intact rather than being
			// rejected as an unknown flag.
			SkipFlagParsing: true,
			ArgsUsage:       "<offset>",
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "device", Usage: "Target device ID"},
				&cli.StringFlag{Name: "player", Aliases: []string{"p"}, Usage: "Player name"},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				opts, err := splitSeekArgs(cmd.Args().Slice())
				if errors.Is(err, errSeekHelp) {
					return cli.ShowSubcommandHelp(cmd)
				}
				if err != nil {
					return err
				}
				seek, err := parseSeek(opts.offset)
				if err != nil {
					return fmt.Errorf("seek: %w", err)
				}
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				return cl.MprisSeek(opts.device, opts.player, seek)
			},
		},
		{
			Name:      "raw",
			Usage:     "Dump raw MPRIS debug state as JSON (local players)",
			ArgsUsage: "",
			Action: func(ctx context.Context, cmd *cli.Command) error {
				cl, err := getClient(cmd)
				if err != nil {
					return err
				}
				status, err := cl.MprisStatus()
				if err != nil {
					return err
				}
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(status)
			},
		},
	},
}
