//go:build darwin

package bluetooth

import (
	"context"
	"fmt"
	"testing"

	"github.com/bethropolis/kcd/internal/bluetooth/macbridge"
	"github.com/bethropolis/kcd/internal/bluetooth/sdp"
)

func TestClassifyDialErrorDarwin(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want DialAction
	}{
		{name: "link inherited", err: macbridge.ErrLinkInherited, want: DialActionRetryLinkRefresh},
		{
			name: "link inherited wrapped",
			err:  fmt.Errorf("bluetooth: dial AA:BB:CC:DD:EE:FF: %w", macbridge.ErrLinkInherited),
			want: DialActionRetryLinkRefresh,
		},
		{name: "link refresh", err: macbridge.ErrLinkRefresh, want: DialActionRetryLinkRefresh},
		{
			name: "link refresh wrapped",
			err:  fmt.Errorf("macbridge: refresh: %w", macbridge.ErrLinkRefresh),
			want: DialActionRetryLinkRefresh,
		},
		{name: "not paired", err: macbridge.ErrNotPaired, want: DialActionWaitAvailable},
		{
			name: "not paired wrapped",
			err:  fmt.Errorf("bluetooth: dial: %w", macbridge.ErrNotPaired),
			want: DialActionWaitAvailable,
		},
		{name: "not power on", err: macbridge.ErrNotPowerOn, want: DialActionWaitAvailable},
		{
			name: "ambiguous service",
			err:  fmt.Errorf("%w: channel 5 (handle 0x00010001), channel 9 (handle 0x00010002)", sdp.ErrAmbiguousService),
			want: DialActionRetryAmbiguousService,
		},
		{
			name: "ambiguous service wrapped",
			err:  fmt.Errorf("bluetooth: dial: %w", fmt.Errorf("%w: channel 5, channel 9", sdp.ErrAmbiguousService)),
			want: DialActionRetryAmbiguousService,
		},
		{
			name: "dial timeout wraps deadline",
			err:  fmt.Errorf("%w: %w", macbridge.ErrDialTimeout, context.DeadlineExceeded),
			want: DialActionRetryTransient,
		},
		{name: "no service", err: macbridge.ErrNoService, want: DialActionRetryTransient},
		{name: "connect first", err: macbridge.ErrConnectFirst, want: DialActionRetryTransient},
		{name: "bare deadline", err: context.DeadlineExceeded, want: DialActionRetryTransient},
		{name: "nil", err: nil, want: DialActionNone},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyDialError(tc.err); got != tc.want {
				t.Fatalf("ClassifyDialError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
