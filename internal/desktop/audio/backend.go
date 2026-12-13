// Package audio provides shared desktop audio controls for independent plugins.
package audio

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/bethropolis/kcd/internal/sysexec"
)

// Backend controls the default desktop audio sink.
type Backend struct {
	exec *sysexec.Exec
	mu   sync.Mutex
	name string
}

// New detects wpctl first, then pactl, using exec for all process access.
func New(exec *sysexec.Exec) *Backend {
	return NewForOS(runtime.GOOS, exec)
}

// NewForOS selects the platform audio command, using goos to keep selection testable.
func NewForOS(goos string, exec *sysexec.Exec) *Backend {
	if exec == nil {
		exec = sysexec.New(nil)
	}
	if goos == "darwin" {
		return &Backend{exec: exec, name: "osascript"}
	}
	if _, err := exec.LookPath("wpctl"); err == nil {
		return &Backend{exec: exec, name: "wpctl"}
	}
	if _, err := exec.LookPath("pactl"); err == nil {
		return &Backend{exec: exec, name: "pactl"}
	}
	return &Backend{exec: exec}
}

// Available reports whether a supported audio command was found.
func (b *Backend) Available() bool { return b != nil && b.currentName() != "" }

// Name returns the selected command backend.
func (b *Backend) Name() string {
	if b == nil {
		return ""
	}
	return b.currentName()
}

func (b *Backend) currentName() string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.name
}

// fallbackToPactl switches wpctl to pactl when pactl is installed. A
// present-but-broken wpctl (wrong session, dead WirePlumber) otherwise
// disables audio control permanently despite a working pactl.
func (b *Backend) fallbackToPactl() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.name != "wpctl" {
		return false
	}
	if _, err := b.exec.LookPath("pactl"); err != nil {
		return false
	}
	b.name = "pactl"
	return true
}

// Read returns the default sink volume and mute state.
// Read returns the default sink volume and mute state. A failed wpctl
// call falls back to pactl once (see fallbackToPactl).
func (b *Backend) Read(ctx context.Context) (int, bool, error) {
	volume, muted, err := b.read(ctx)
	if err != nil && b.fallbackToPactl() {
		return b.read(ctx)
	}
	return volume, muted, err
}

// Set applies volume and mute state to the default sink.
func (b *Backend) Set(ctx context.Context, volume int, muted bool) error {
	if err := b.set(ctx, volume, muted); err != nil {
		if b.fallbackToPactl() {
			return b.set(ctx, volume, muted)
		}
		return err
	}
	return nil
}

// SetVolume updates only the default sink's volume, preserving its mute state.
func (b *Backend) SetVolume(ctx context.Context, volume int) error {
	if err := b.setVolume(ctx, volume); err != nil {
		if b.fallbackToPactl() {
			return b.setVolume(ctx, volume)
		}
		return err
	}
	return nil
}

// SetMuted updates only the default sink's mute state.
func (b *Backend) SetMuted(ctx context.Context, muted bool) error {
	if err := b.setMuted(ctx, muted); err != nil {
		if b.fallbackToPactl() {
			return b.setMuted(ctx, muted)
		}
		return err
	}
	return nil
}

func (b *Backend) read(ctx context.Context) (int, bool, error) {
	name := b.currentName()
	if b == nil || name == "" {
		return 0, false, fmt.Errorf("audio: no backend available")
	}
	if name == "wpctl" {
		out, err := b.exec.Output(ctx, "wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@")
		if err != nil {
			return 0, false, err
		}
		line := strings.TrimSpace(string(out))
		muted := strings.Contains(line, "[MUTED]")
		fields := strings.Fields(strings.ReplaceAll(line, "[MUTED]", ""))
		if len(fields) < 2 {
			return 0, muted, fmt.Errorf("audio: parse wpctl volume %q", line)
		}
		value, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return 0, muted, fmt.Errorf("audio: parse wpctl volume: %w", err)
		}
		return int(math.Round(value * 100)), muted, nil
	}
	if name == "osascript" {
		volumeOut, err := b.exec.Output(ctx, "osascript", "-e", "output volume of (get volume settings)")
		if err != nil {
			return 0, false, fmt.Errorf("audio: read macOS output volume: %w", err)
		}
		volumeText := strings.TrimSpace(string(volumeOut))
		if volumeText == "missing value" {
			return 0, false, fmt.Errorf("audio: macOS output volume is missing value")
		}
		volume, err := strconv.Atoi(volumeText)
		if err != nil || volume < 0 || volume > 100 {
			return 0, false, fmt.Errorf("audio: parse macOS output volume %q", volumeText)
		}
		mutedOut, err := b.exec.Output(ctx, "osascript", "-e", "output muted of (get volume settings)")
		if err != nil {
			return 0, false, fmt.Errorf("audio: read macOS mute state: %w", err)
		}
		mutedText := strings.TrimSpace(string(mutedOut))
		if mutedText == "missing value" {
			return 0, false, fmt.Errorf("audio: macOS mute state is missing value")
		}
		muted, err := strconv.ParseBool(mutedText)
		if err != nil {
			return 0, false, fmt.Errorf("audio: parse macOS mute state %q: %w", mutedText, err)
		}
		return volume, muted, nil
	}
	out, err := b.exec.Output(ctx, "pactl", "get-sink-volume", "@DEFAULT_SINK@")
	if err != nil {
		return 0, false, err
	}
	volume := -1
	for _, field := range strings.Fields(string(out)) {
		if strings.HasSuffix(field, "%") {
			if value, parseErr := strconv.Atoi(strings.TrimSuffix(field, "%")); parseErr == nil {
				volume = value
				break
			}
		}
	}
	if volume < 0 {
		return 0, false, fmt.Errorf("audio: parse pactl volume")
	}
	muteOut, err := b.exec.Output(ctx, "pactl", "get-sink-mute", "@DEFAULT_SINK@")
	if err != nil {
		return 0, false, err
	}
	return volume, strings.Contains(string(muteOut), "yes"), nil
}

// Set applies volume and mute state to the default sink.
func (b *Backend) set(ctx context.Context, volume int, muted bool) error {
	name := b.currentName()
	if b == nil || name == "" {
		return fmt.Errorf("audio: no backend available")
	}
	if volume < 0 || volume > 100 {
		return fmt.Errorf("audio: volume %d outside 0–100", volume)
	}
	if name == "wpctl" {
		if _, err := b.exec.Run(ctx, "wpctl", "set-volume", "@DEFAULT_AUDIO_SINK@", strconv.Itoa(volume)+"%"); err != nil {
			return err
		}
		arg := "0"
		if muted {
			arg = "1"
		}
		_, err := b.exec.Run(ctx, "wpctl", "set-mute", "@DEFAULT_AUDIO_SINK@", arg)
		return err
	}
	if name == "osascript" {
		if _, err := b.exec.Run(ctx, "osascript", "-e", fmt.Sprintf("set volume output volume %d", volume)); err != nil {
			return fmt.Errorf("audio: set macOS output volume: %w", err)
		}
		return b.setOSAScriptMuted(ctx, muted)
	}
	if _, err := b.exec.Run(ctx, "pactl", "set-sink-volume", "@DEFAULT_SINK@", strconv.Itoa(volume)+"%"); err != nil {
		return err
	}
	arg := "false"
	if muted {
		arg = "true"
	}
	_, err := b.exec.Run(ctx, "pactl", "set-sink-mute", "@DEFAULT_SINK@", arg)
	return err
}

// SetVolume updates only the default sink's volume, preserving its mute state.
func (b *Backend) setVolume(ctx context.Context, volume int) error {
	name := b.currentName()
	if b == nil || name == "" {
		return fmt.Errorf("audio: no backend available")
	}
	if volume < 0 || volume > 100 {
		return fmt.Errorf("audio: volume %d outside 0–100", volume)
	}
	if name == "wpctl" {
		_, err := b.exec.Run(ctx, "wpctl", "set-volume", "@DEFAULT_AUDIO_SINK@", strconv.Itoa(volume)+"%")
		return err
	}
	if name == "osascript" {
		_, err := b.exec.Run(ctx, "osascript", "-e", fmt.Sprintf("set volume output volume %d", volume))
		return err
	}
	_, err := b.exec.Run(ctx, "pactl", "set-sink-volume", "@DEFAULT_SINK@", strconv.Itoa(volume)+"%")
	return err
}

// SetMuted updates only the default sink's mute state.
func (b *Backend) setMuted(ctx context.Context, muted bool) error {
	name := b.currentName()
	if b == nil || name == "" {
		return fmt.Errorf("audio: no backend available")
	}
	if name == "wpctl" {
		arg := "0"
		if muted {
			arg = "1"
		}
		_, err := b.exec.Run(ctx, "wpctl", "set-mute", "@DEFAULT_AUDIO_SINK@", arg)
		return err
	}
	if name == "osascript" {
		return b.setOSAScriptMuted(ctx, muted)
	}
	arg := "false"
	if muted {
		arg = "true"
	}
	_, err := b.exec.Run(ctx, "pactl", "set-sink-mute", "@DEFAULT_SINK@", arg)
	return err
}

func (b *Backend) setOSAScriptMuted(ctx context.Context, muted bool) error {
	value := "false"
	if muted {
		value = "true"
	}
	if _, err := b.exec.Run(ctx, "osascript", "-e", "set volume output muted "+value); err != nil {
		return fmt.Errorf("audio: set macOS mute state: %w", err)
	}
	return nil
}
