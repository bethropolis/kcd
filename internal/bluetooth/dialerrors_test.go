package bluetooth

import (
	"errors"
	"fmt"
	"testing"
)

func TestClassifyDialErrorCommon(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want DialAction
	}{
		{name: "nil", err: nil, want: DialActionNone},
		{name: "unknown", err: errors.New("boom"), want: DialActionRetryTransient},
		{name: "wrapped unknown", err: fmt.Errorf("bluetooth: dial: %w", errors.New("boom")), want: DialActionRetryTransient},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyDialError(tc.err); got != tc.want {
				t.Fatalf("ClassifyDialError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestDialActionString(t *testing.T) {
	tests := []struct {
		action DialAction
		want   string
	}{
		{DialActionRetryTransient, "retry-transient"},
		{DialActionRetryLinkRefresh, "retry-link-refresh"},
		{DialActionRetryAmbiguousService, "retry-ambiguous-service"},
		{DialActionWaitAvailable, "wait-available"},
		{DialActionNone, "none"},
		{DialAction(99), "dial-action-99"},
	}
	for _, tc := range tests {
		if got := tc.action.String(); got != tc.want {
			t.Errorf("DialAction(%d).String() = %q, want %q", int(tc.action), got, tc.want)
		}
	}
}
