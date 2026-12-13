package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

var watchCmd = &cli.Command{

	Name:  "watch",
	Usage: "Monitor real-time events from the daemon (notifications, battery, transfers)",
	Flags: []cli.Flag{
		&cli.StringSliceFlag{
			Name:    "events",
			Aliases: []string{"e"},
			Usage:   "Filter events by type (e.g. device.connected, battery.update)",
		},
		&cli.StringSliceFlag{
			Name:  "handles",
			Usage: "Claim a client capability (e.g. notifications: this watch receives notification events and the daemon suppresses its own popups)",
		},
		&cli.BoolFlag{
			Name:  "json",
			Usage: "Output raw NDJSON instead of human-readable text",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		cl, err := getClient(cmd)
		if err != nil {
			return err
		}

		isJSON := cmd.Bool("json")
		// The palette is used only by the human-readable branch below, so
		// --json output is never colored.
		palette := termcolor.For(os.Stdout)

		watchCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		go func() {
			select {
			case <-stop:
				cancel()
			case <-watchCtx.Done():
			}
		}()

		ch := make(chan events.Event, 64)

		// Resume cursor: reconnects ask the daemon to replay after the
		// last sequence we actually received, instead of starting over.
		var lastSeq atomic.Uint64
		go func() {
			for ev := range ch {
				switch {
				case ev.Type == events.TypeStreamGap:
					lastSeq.Store(0)
				case ev.Seq > 0:
					lastSeq.Store(ev.Seq)
				}
				if isJSON {
					b, _ := json.Marshal(ev)
					fmt.Println(string(b))
				} else {
					fmt.Print(formatEventStyled(ev, palette))
				}
			}
		}()

		backoff := 1 * time.Second
		maxBackoff := 30 * time.Second

		for {
			if watchCtx.Err() != nil {
				return nil
			}

			start := time.Now()
			err := cl.WatchWithOptions(watchCtx, client.WatchOptions{
				Filters: cmd.StringSlice("events"),
				Handles: cmd.StringSlice("handles"),
				Since:   lastSeq.Load(),
			}, ch)

			if err != nil {
				if errors.Is(err, context.Canceled) {
					return nil
				}
				fmt.Fprintf(os.Stderr, "Daemon disconnected or not running: %v. Reconnecting in %v...\n", err, backoff)
			}

			if time.Since(start) > 5*time.Second {
				backoff = 1 * time.Second
			}

			select {
			case <-time.After(backoff):
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
			case <-watchCtx.Done():
				return nil
			}
		}
	},
}

func watchDevices(ctx context.Context, cl *client.Client, pairedOnly, connectedOnly, bluetoothOnly bool) error {
	devs, err := cl.Devices()
	if err != nil {
		return err
	}
	printDeviceTable(filterDevices(devs, pairedOnly, connectedOnly, bluetoothOnly))

	watchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case <-stop:
			cancel()
		case <-watchCtx.Done():
		}
	}()

	filters := []string{"device.connected", "device.disconnected", "device.added", "device.removed"}
	ch := make(chan events.Event, 8)
	canClear := stdoutIsTerminal(os.Stdout)
	go func() {
		for range ch {
			devs, err := cl.Devices()
			if err != nil {
				continue
			}
			fmt.Print(clearScreenSequence(canClear))
			printDeviceTable(filterDevices(devs, pairedOnly, connectedOnly, bluetoothOnly))
		}
	}()

	return cl.Watch(watchCtx, filters, ch)
}

// stdoutIsTerminal reports whether f is a character device, the stdlib signal
// termcolor uses for a terminal.
func stdoutIsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// clearScreenSequence returns the clear-and-home escape only when canClear
// is true, because writing it to a pipe embeds control bytes in captured output.
func clearScreenSequence(canClear bool) string {
	if !canClear {
		return ""
	}
	return "\033[2J\033[H"
}
