package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/urfave/cli/v3"
)

var clipboardCmd = &cli.Command{
	Name:      "clipboard",
	Usage:     "Sync local clipboard content to a device",
	ArgsUsage: "[device]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "watch",
			Aliases: []string{"w"},
			Usage:   "Watch for local clipboard changes and auto-sync to connected devices",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Bool("watch") {
			return clipboardWatch(ctx, cmd)
		}

		cl, err := getClient(cmd)
		if err != nil {
			return err
		}

		dev, err := resolveDevice(cmd, cl)
		if err != nil {
			return err
		}
		targetID := dev.ID
		result, err := cl.ClipboardPushResult(targetID)
		if err != nil {
			return err
		}
		name := result.DeviceName
		if name == "" {
			name = dev.Name
		}
		if name == "" {
			name = targetID
		}
		if result.Kind == "none" {
			fmt.Println("Clipboard is empty; nothing sent")
			return nil
		}
		if result.Kind == "image" {
			fmt.Printf("Clipboard image sent to %s (%s)\n", name, result.File)
			return nil
		}
		fmt.Printf("Clipboard sent to %s\n", name)
		return nil
	},
}

func clipboardWatch(ctx context.Context, cmd *cli.Command) error {
	if runtime.GOOS == "darwin" {
		return clipboardWatchDarwin(ctx, cmd)
	}
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		return fmt.Errorf("clipboard --watch requires a Wayland session (WAYLAND_DISPLAY not set)")
	}

	self, err := os.Executable()
	if err != nil {
		self = "kcd"
	}

	fmt.Println("Watching for clipboard changes (Ctrl+C to stop)…")

	for {
		if ctx.Err() != nil {
			return nil
		}
		cmd := exec.CommandContext(ctx, "wl-paste", "--watch", self, "clipboard")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			fmt.Fprintf(os.Stderr, "clipboard watch error: %v\n", err)
			// A failing wl-paste returns instantly; without this the loop
			// pegs a core and floods stderr.
			time.Sleep(2 * time.Second)
		}
	}
}

func clipboardWatchDarwin(ctx context.Context, cmd *cli.Command) error {
	cl, err := getClient(cmd)
	if err != nil {
		return err
	}
	deviceID, err := resolveDeviceID(cmd, cl)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	fmt.Println("Watching for clipboard changes (Ctrl+C to stop)…")
	return watchClipboardChanges(ctx, ticker.C, readMacClipboard, func(context.Context) error {
		return cl.ClipboardPush(deviceID)
	})
}

func readMacClipboard(ctx context.Context) (string, error) {
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(readCtx, "pbpaste").Output()
	if err != nil {
		return "", fmt.Errorf("read clipboard: %w", err)
	}
	return string(out), nil
}

func watchClipboardChanges(ctx context.Context, ticks <-chan time.Time, read func(context.Context) (string, error), push func(context.Context) error) error {
	previous, err := read(ctx)
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticks:
			current, err := read(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "clipboard watch read error: %v\n", err)
				continue
			}
			if current == previous {
				continue
			}
			previous = current
			if current == "" {
				continue
			}
			if err := push(ctx); err != nil {
				return err
			}
		}
	}
}
