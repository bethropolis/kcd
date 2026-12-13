package macbridge

import "errors"

var (
	// ErrBridgeClosed reports that the bridge or one of its queues has closed.
	ErrBridgeClosed = errors.New("macbridge: bridge closed")
	// ErrQueueOverflow reports that a bounded queue rejected new work.
	ErrQueueOverflow = errors.New("macbridge: queue overflow")
	// ErrNotPaired reports that macOS does not consider the device bonded.
	ErrNotPaired = errors.New("macbridge: device is not paired in macOS Bluetooth settings")
	// ErrNoService reports that the KDE Connect RFCOMM service was not found.
	ErrNoService = errors.New("macbridge: KDE Connect RFCOMM service not found")
	// ErrNotPowerOn reports that the Bluetooth controller is powered off.
	ErrNotPowerOn = errors.New("macbridge: Bluetooth controller is powered off")
	// ErrCallbackUnavailable reports that a required Objective-C symbol or
	// delegate method is missing.
	ErrCallbackUnavailable = errors.New("macbridge: Objective-C callback unavailable")
	// ErrFrameworkUnavailable reports that Foundation, CoreFoundation, or
	// IOBluetooth could not be loaded or resolved on this Mac. It is the only
	// bridge-open failure that means the platform itself lacks the backend.
	ErrFrameworkUnavailable = errors.New("macbridge: IOBluetooth framework unavailable")
	// ErrBadWriteCount reports a channel write count larger than the chunk.
	ErrBadWriteCount = errors.New("macbridge: channel reported an invalid write count")
	// ErrIncomingUnverified reports that incoming support is withheld until
	// native evidence proves the bond check precedes the first data callback.
	ErrIncomingUnverified = errors.New("macbridge: incoming RFCOMM is unverified and disabled")
	// ErrIncomingNoDevice reports an incoming channel without a peer address.
	ErrIncomingNoDevice = errors.New("macbridge: incoming channel has no device/address")
	// ErrIncomingUnbonded reports an incoming channel from an unbonded peer.
	ErrIncomingUnbonded = errors.New("macbridge: incoming channel from unbonded device")
	// ErrIncomingDuplicate reports an incoming address that already has a
	// live channel.
	ErrIncomingDuplicate = errors.New("macbridge: incoming address already has a live channel")
	// ErrLinkRefresh reports that an ACL link inherited from another client
	// could not be torn down before this bridge's first dial.
	ErrLinkRefresh = errors.New("macbridge: Bluetooth link refresh failed")

	// ErrLinkInherited reports that the device's ACL link was opened by
	// another client after the pre-dial refresh; dialing over it hangs.
	ErrLinkInherited = errors.New("macbridge: Bluetooth link opened by another client")

	// ErrConnectFirst reports that the Bluetooth baseband link could not be
	// established before service discovery, so no SDP/RFCOMM work was started.
	ErrConnectFirst = errors.New("macbridge: Bluetooth baseband connection failed")
	// ErrDialTimeout reports that the Bluetooth dial did not complete. If it
	// repeats, IOBluetooth is in a stuck session state that only a Mac
	// Bluetooth power cycle clears (see docs/MACOS_BLUETOOTH.md).
	ErrDialTimeout = errors.New("macbridge: Bluetooth dial timed out; toggle Mac Bluetooth off/on if this repeats")
	// ErrPowerWatchUnsupported reports that macOS controller power and system
	// sleep/wake transitions have no verified non-polling source in the daemon
	// launch context. The watcher still reports the measured initial state.
	ErrPowerWatchUnsupported = errors.New("macbridge: macOS power transitions have no verified notification source")
)
