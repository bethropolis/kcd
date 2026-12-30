package config

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/protocol"
)

// Validate checks required fields and returns an error if any are invalid.
func (c *Config) Validate() error {
	if err := c.validateDurations(); err != nil {
		return err
	}
	if c.RunCommand.DefaultTimeout <= 0 {
		return fmt.Errorf("config: runcommand default_timeout must be positive")
	}
	for event, hook := range c.Hooks {
		if event == "" || len(hook.Command) == 0 || hook.Command[0] == "" {
			return fmt.Errorf("config: hook %q must have a command", event)
		}
		if strings.Contains(hook.Command[0], "{") {
			return fmt.Errorf("config: hook %q executable must be a literal path or name, not a placeholder", event)
		}
		if hook.Timeout < 0 || hook.Debounce < 0 {
			return fmt.Errorf("config: hook %q durations cannot be negative", event)
		}
	}
	if err := validateNotifyBackend(runtime.GOOS, c.Backends.Notify); err != nil {
		return err
	}
	// Interactive prompts were removed rather than left silently behaving
	// as auto-accept; reject the old value with guidance instead.
	if c.Share.Accept == "ask" {
		return fmt.Errorf("config: share.accept \"ask\" is no longer supported (prompts removed); use \"always\" or \"never\"")
	}
	if c.Pairing.AcceptRequests == "ask" {
		return fmt.Errorf("config: pairing.accept_requests \"ask\" is no longer supported (prompts removed); use \"auto\" or \"never\"")
	}
	// Handlers gate on =="never" only, so a typo'd value would otherwise
	// silently behave as always/auto-accept. Allowlists keep that closed.
	switch c.Share.Accept {
	case "always", "auto", "never":
	default:
		return fmt.Errorf("config: invalid share.accept %q (expected always, auto, never)", c.Share.Accept)
	}
	switch c.Pairing.AcceptRequests {
	case "auto", "never":
	default:
		return fmt.Errorf("config: invalid pairing.accept_requests %q (expected auto, never)", c.Pairing.AcceptRequests)
	}
	if c.SFTP.Backend != "" && c.SFTP.Backend != "auto" && c.SFTP.Backend != "native" && c.SFTP.Backend != "sshfs" {
		return fmt.Errorf("config: invalid sftp backend %q (expected auto, native, sshfs)", c.SFTP.Backend)
	}
	if protocol.SanitizeDeviceName(c.DeviceName) == "" {
		return fmt.Errorf("config: device_name is required")
	}
	switch c.DeviceType {
	case "desktop", "laptop", "phone", "tablet", "tv":
	default:
		return fmt.Errorf("config: invalid device_type %q (expected desktop, laptop, phone, tablet, tv)", c.DeviceType)
	}
	if c.TCPPort < protocol.TCPPortMin || c.TCPPort > protocol.TCPPortMax {
		return fmt.Errorf("config: tcp_port must be %d-%d, got %d", protocol.TCPPortMin, protocol.TCPPortMax, c.TCPPort)
	}

	for _, u := range []string{c.Battery.LowUrgency, c.Battery.FullUrgency} {
		if u != "" {
			switch u {
			case "low", "normal", "critical":
			default:
				return fmt.Errorf("config: invalid battery urgency %q (expected low, normal, critical)", u)
			}
		}
	}

	if c.Share.PortMin < 1 || c.Share.PortMin > 65535 || c.Share.PortMax < 1 || c.Share.PortMax > 65535 {
		return fmt.Errorf("config: share ports must be 1-65535")
	}
	if c.Share.PortMin > c.Share.PortMax {
		return fmt.Errorf("config: share port_min (%d) cannot be greater than port_max (%d)", c.Share.PortMin, c.Share.PortMax)
	}
	if c.Share.MaxFileSize <= 0 || c.Share.MaxFileSize > 1<<50 {
		return fmt.Errorf("config: share max_file_size must be between 1 and 1125899906842624 bytes")
	}

	if c.PruneStaleThreshold != "" {
		if _, err := time.ParseDuration(c.PruneStaleThreshold); err != nil {
			return fmt.Errorf("config: invalid prune_stale_threshold %q: %w", c.PruneStaleThreshold, err)
		}
	}

	switch c.Mousepad.Backend {
	case "auto", "native", "ydotool", "xdotool", "uinput", "cliclick": // Legacy configs remain valid; macOS maps cliclick to native input.
	default:
		return fmt.Errorf("config: invalid mousepad backend %q (expected auto, native, ydotool, xdotool, uinput)", c.Mousepad.Backend)
	}

	switch c.Presenter.Backend {
	case "", "auto", "native", "cliclick": // Legacy configs remain valid; macOS uses native input.
	default:
		return fmt.Errorf("config: invalid presenter backend %q (expected auto, native)", c.Presenter.Backend)
	}

	return nil
}

// validateNotifyBackend checks the notify backend against the platform:
// a Linux tool name in a macOS config (or osascript on Linux) would pass
// a platform-blind validation and then silently no-op at runtime.
func validateNotifyBackend(goos, backend string) error {
	switch backend {
	case "auto", "none":
		return nil
	}
	if goos == "darwin" {
		if backend == "osascript" {
			return nil
		}
		return fmt.Errorf("config: invalid notify backend %q for macOS (expected auto, osascript, none)", backend)
	}
	switch backend {
	case "notify-send", "dbus":
		return nil
	}
	return fmt.Errorf("config: invalid notify backend %q", backend)
}
