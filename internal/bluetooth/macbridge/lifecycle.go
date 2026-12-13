package macbridge

// PowerEventKind classifies a lifecycle transition.
type PowerEventKind int

const (
	// PowerDown means the controller powered off, was lost, or sleep began.
	PowerDown PowerEventKind = iota
	// PowerUp means the controller powered on or the platform service returned.
	PowerUp
	// PowerWake means the system reported a wake without a matching sleep.
	PowerWake
)

// PowerEvent is one lifecycle transition from the platform.
type PowerEvent struct {
	Kind   PowerEventKind
	Reason string
}

// PowerTransitionsSupported reports whether a verified non-polling source for
// controller power transitions exists. The source is the public
// IOBluetoothHostControllerPoweredOnNotification and
// IOBluetoothHostControllerPoweredOffNotification names declared in the SDK
// (IOBluetooth/objc/IOBluetoothHostController.h). A hardware probe on
// macOS 27.2 (2026-12-12) cycled the radio with blueutil while observing both
// notification centres: every transition arrived on the in-process
// NSNotificationCenter default centre and none on
// NSDistributedNotificationCenter, and delivery required a retained
// [IOBluetoothHostController defaultController]. End-to-end delivery through
// the bridge was verified in the daemon's main-run-loop configuration (an
// unpumped dedicated run loop observed no delivery), and the bridge
// re-posts handling onto its run loop accordingly. System sleep/wake is not
// claimed: no NSWorkspace source is wired, so PowerWake is never emitted by
// the bridge.
func PowerTransitionsSupported() bool { return true }

// PowerTransitionSupport returns nil when transition events can be delivered and
// a typed error otherwise. Callers use it to explain why a transition channel
// stays silent without substituting a timer or inventing state.
func PowerTransitionSupport() error {
	if PowerTransitionsSupported() {
		return nil
	}
	return ErrPowerWatchUnsupported
}
