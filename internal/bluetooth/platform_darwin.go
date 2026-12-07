//go:build darwin

package bluetooth

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/bethropolis/kcd/internal/log"
)

// Backend returns the Bluetooth backend name for this platform.
func Backend() string { return "IOBluetooth" }

// Probe reports that the macOS Bluetooth transport is not implemented yet.
func Probe(_ context.Context, adapter string) error {
	detail := "IOBluetooth transport is not implemented on macOS yet"
	if strings.TrimSpace(adapter) != "" {
		detail += fmt.Sprintf("; adapter %q is ignored", strings.TrimSpace(adapter))
	}
	return fmt.Errorf("%w: %s", ErrUnsupported, detail)
}

func newPlatform(adapter string, _ log.Logger, _ func(address string, raw net.Conn, incoming bool)) (platform, error) {
	detail := "IOBluetooth transport is not implemented on macOS yet"
	if strings.TrimSpace(adapter) != "" {
		detail += fmt.Sprintf("; adapter %q is ignored", strings.TrimSpace(adapter))
	}
	return nil, fmt.Errorf("%w: %s", ErrUnsupported, detail)
}
