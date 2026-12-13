package bluetooth

import "fmt"

// DialAction is the reconnect policy for one failed Bluetooth dial. It is a
// cause class, not a retry command: the daemon's backoff still owns timing.
type DialAction int

const (
	// DialActionRetryTransient is the retry-with-backoff class for
	// unclassified failures and other transient dial errors. It is the zero
	// value so an unclassified action can never silently stop reconnecting.
	DialActionRetryTransient DialAction = iota
	// DialActionRetryLinkRefresh covers a link inherited from another client
	// or a failed pre-dial link refresh. The next dial refreshes again, so
	// retrying at the normal backoff is expected to clear it.
	DialActionRetryLinkRefresh
	// DialActionRetryAmbiguousService covers duplicate SDP records with
	// different channels. The wrapped error names the channels; retrying is
	// transient because the phone may republish exactly one record.
	DialActionRetryAmbiguousService
	// DialActionWaitAvailable covers failures no dial can fix until the
	// transport itself changes: the device is not OS-paired, or the
	// controller is powered off. Reconnecting must wait for the
	// availability handler instead of backing off pointlessly.
	DialActionWaitAvailable
	// DialActionNone means there is no error to act on.
	DialActionNone
)

// String returns a stable label for logs and tests.
func (a DialAction) String() string {
	switch a {
	case DialActionRetryTransient:
		return "retry-transient"
	case DialActionRetryLinkRefresh:
		return "retry-link-refresh"
	case DialActionRetryAmbiguousService:
		return "retry-ambiguous-service"
	case DialActionWaitAvailable:
		return "wait-available"
	case DialActionNone:
		return "none"
	default:
		return fmt.Sprintf("dial-action-%d", int(a))
	}
}

// ClassifyDialError maps a dial error, as returned wrapped by the platform
// backend, to its reconnect action. Unrecognised errors keep the historical
// behaviour: retry with backoff.
func ClassifyDialError(err error) DialAction {
	if err == nil {
		return DialActionNone
	}
	return classifyDialError(err)
}
