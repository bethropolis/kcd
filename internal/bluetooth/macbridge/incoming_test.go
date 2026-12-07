package macbridge

import (
	"errors"
	"testing"
)

func TestAdmitIncoming(t *testing.T) {
	tests := []struct {
		name      string
		address   string
		bonded    bool
		closed    bool
		want      string
		wantError error
	}{
		{name: "bonded colon", address: "AA:BB:CC:DD:EE:FF", bonded: true, want: "AA:BB:CC:DD:EE:FF"},
		{name: "bonded hyphen", address: "aa-bb-cc-dd-ee-ff", bonded: true, want: "AA:BB:CC:DD:EE:FF"},
		{name: "unbonded", address: "AA:BB:CC:DD:EE:FF", bonded: false, wantError: ErrIncomingUnbonded},
		{name: "closed", address: "AA:BB:CC:DD:EE:FF", bonded: true, closed: true, wantError: ErrBridgeClosed},
		{name: "empty", address: "", bonded: true, wantError: ErrIncomingNoDevice},
		{name: "invalid", address: "not-a-mac", bonded: true, wantError: ErrIncomingNoDevice},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := AdmitIncoming(tt.address, tt.bonded, tt.closed)
			if tt.wantError != nil {
				if !errors.Is(err, tt.wantError) {
					t.Fatalf("AdmitIncoming(%q) error = %v, want %v", tt.address, err, tt.wantError)
				}
				if got != "" {
					t.Fatalf("AdmitIncoming(%q) returned address %q on error", tt.address, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("AdmitIncoming(%q): %v", tt.address, err)
			}
			if got != tt.want {
				t.Fatalf("AdmitIncoming(%q) = %q, want %q", tt.address, got, tt.want)
			}
		})
	}
}

func TestAddressClaims(t *testing.T) {
	claims := NewAddressClaims()
	const address = "AA:BB:CC:DD:EE:FF"

	if got := claims.Claim(address, 1); got != ClaimAccepted {
		t.Fatalf("first claim = %v, want accepted", got)
	}
	if got := claims.Claim(address, 1); got != ClaimSameChannel {
		t.Fatalf("same channel claim = %v, want same", got)
	}
	if got := claims.Claim(address, 2); got != ClaimSuperseded {
		t.Fatalf("different channel claim = %v, want superseded", got)
	}
	if winner, ok := claims.Live(address); !ok || winner != 1 {
		t.Fatalf("winner = %d/%v, want 1/true", winner, ok)
	}

	claims.Release(address, 2)
	if winner, ok := claims.Live(address); !ok || winner != 1 {
		t.Fatalf("loser release evicted winner: %d/%v", winner, ok)
	}
	claims.Release(address, 1)
	if _, ok := claims.Live(address); ok {
		t.Fatal("winner release did not clear the claim")
	}
	if got := claims.Claim(address, 3); got != ClaimAccepted {
		t.Fatalf("claim after release = %v, want accepted", got)
	}
	claims.Close()
	if got := claims.Claim(address, 4); got != ClaimSuperseded {
		t.Fatalf("claim after close = %v, want superseded", got)
	}
}
