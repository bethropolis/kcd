package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugins/pair"
	"github.com/bethropolis/kcd/internal/protocol"
)

// pairDialTimeout bounds the synchronous on-demand dial in the pair hook:
// long enough for a LAN dial plus handshake, short enough that the pair
// RPC answers well inside the pairing window.
const pairDialTimeout = 30 * time.Second

// makePairDialHook creates the hook used to connect to a disconnected device
// on explicit user pair request. It dials synchronously and returns the
// verification code, so a failed dial (or a code the user must compare on
// the phone screen) is reported by the pair RPC itself instead of a
// premature OK from a fire-and-forget goroutine.
func makePairDialHook(ctx context.Context, env *transportEnv, pairPlugin *pair.PairPlugin) func(deviceID string) (string, error) {
	return func(deviceID string) (string, error) {
		dev, ok := env.devices.Get(deviceID)
		if !ok {
			return "", fmt.Errorf("device not found")
		}
		if dev.State() == device.StatePaired {
			return "", fmt.Errorf("device already paired")
		}
		dev.RequestPairDial(config.Duration(env.cfg.Pairing.IntentTTL))
		ip, port := dev.DiscoveryAddr()
		if ip == nil {
			return "", fmt.Errorf("device address unknown yet, wait for discovery and retry")
		}
		if port == 0 {
			port = env.cfg.TCPPort
		}
		dialCtx, cancel := context.WithTimeout(ctx, pairDialTimeout)
		defer cancel()
		env.Dial(dialCtx, ip, port, deviceID, protocol.ProtocolVersion, true)
		if !dev.IsConnected() {
			env.logger.Warn("on-demand pair dial failed", log.String("device_id", deviceID))
			return "", fmt.Errorf("pair dial to %s failed", deviceID)
		}
		dev.ConsumePairDial()
		if pairPlugin == nil {
			return "", nil
		}
		switch dev.State() {
		case device.StatePairRequestedByPeer:
			// Accepting the peer's pending request returns no code, matching
			// the connected-device handlePair path and PairResult's contract.
			if err := pairPlugin.AcceptPairing(dev); err != nil {
				return "", fmt.Errorf("accept pairing: %w", err)
			}
			return "", nil
		case device.StatePaired:
			return "", nil
		default:
			verificationKey, err := pairPlugin.RequestPairing(dev)
			if err != nil {
				return verificationKey, fmt.Errorf("request pairing: %w", err)
			}
			return verificationKey, nil
		}
	}
}
