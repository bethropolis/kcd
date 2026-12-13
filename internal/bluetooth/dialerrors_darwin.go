//go:build darwin

package bluetooth

import (
	"errors"

	"github.com/bethropolis/kcd/internal/bluetooth/macbridge"
	"github.com/bethropolis/kcd/internal/bluetooth/sdp"
)

func classifyDialError(err error) DialAction {
	switch {
	case errors.Is(err, macbridge.ErrNotPaired), errors.Is(err, macbridge.ErrNotPowerOn):
		return DialActionWaitAvailable
	case errors.Is(err, macbridge.ErrLinkInherited), errors.Is(err, macbridge.ErrLinkRefresh):
		return DialActionRetryLinkRefresh
	case errors.Is(err, sdp.ErrAmbiguousService):
		return DialActionRetryAmbiguousService
	default:
		return DialActionRetryTransient
	}
}
