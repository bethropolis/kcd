//go:build !linux && !darwin

package bluetooth

import (
	"context"
	"fmt"
	"net"

	"github.com/bethropolis/kcd/internal/log"
)

// Backend returns the Bluetooth backend name for this platform.
func Backend() string { return "unsupported" }

// Probe reports that this platform has no Bluetooth transport.
func Probe(context.Context, string) error {
	return fmt.Errorf("%w: no Bluetooth backend for this platform", ErrUnsupported)
}

func newPlatform(_ string, _ log.Logger, _ func(address string, raw net.Conn, incoming bool), _ ...bool) (platform, error) {
	return nil, fmt.Errorf("%w: no Bluetooth backend for this platform", ErrUnsupported)
}
