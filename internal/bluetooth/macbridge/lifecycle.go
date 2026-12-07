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
// controller power and system sleep/wake exists. IOKit system power,
// NSWorkspace sleep/wake, and IOBluetooth controller notifications are all
// candidates; none has been proven in the daemon launch context, so the watcher
// deliberately reports only its measured initial state.
func PowerTransitionsSupported() bool { return false }

// PowerTransitionSupport returns nil when transition events can be delivered and
// a typed error otherwise. Callers use it to explain why a transition channel
// stays silent without substituting a timer or inventing state.
func PowerTransitionSupport() error {
	if PowerTransitionsSupported() {
		return nil
	}
	return ErrPowerWatchUnsupported
}
