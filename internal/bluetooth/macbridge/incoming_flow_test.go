package macbridge

import (
	"errors"
	"testing"
)

type flowRecorder struct {
	steps      []string
	address    string
	device     uintptr
	mtu        int
	closeCalls int
	releaseID  uintptr
}

func (r *flowRecorder) flow(overrides func(*IncomingFlow)) IncomingFlow {
	flow := IncomingFlow{
		ChannelID: 42,
		Closed: func() bool {
			r.steps = append(r.steps, "closed")
			return false
		},
		Device: func() uintptr {
			r.steps = append(r.steps, "device")
			return 7
		},
		Address: func(device uintptr) (string, error) {
			r.steps = append(r.steps, "address")
			r.device = device
			return "aa-bb-cc-dd-ee-ff", nil
		},
		Bonded: func(device uintptr) bool {
			r.steps = append(r.steps, "bonded")
			return true
		},
		Claim: func(address string, id uintptr) ClaimResult {
			r.steps = append(r.steps, "claim")
			return ClaimAccepted
		},
		Release: func(address string, id uintptr) {
			r.steps = append(r.steps, "release")
			r.releaseID = id
		},
		MTU: func() (int, error) {
			r.steps = append(r.steps, "mtu")
			return 990, nil
		},
		Accept: func(address string, device uintptr, mtu int) error {
			r.steps = append(r.steps, "accept")
			r.address = address
			r.device = device
			r.mtu = mtu
			return nil
		},
		Close: func() {
			r.steps = append(r.steps, "close")
			r.closeCalls++
		},
	}
	if overrides != nil {
		overrides(&flow)
	}
	return flow
}

func (r *flowRecorder) saw(step string) bool {
	for _, got := range r.steps {
		if got == step {
			return true
		}
	}
	return false
}

func TestRunIncomingFlowBondPrecedesAccept(t *testing.T) {
	var recorder flowRecorder
	address, err := RunIncomingFlow(recorder.flow(nil))
	if err != nil {
		t.Fatal(err)
	}
	if address != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("address = %q, want the canonical form", address)
	}
	want := []string{"closed", "device", "address", "bonded", "claim", "mtu", "accept"}
	if len(recorder.steps) != len(want) {
		t.Fatalf("steps = %v, want %v", recorder.steps, want)
	}
	for i, step := range want {
		if recorder.steps[i] != step {
			t.Fatalf("steps = %v, want %v", recorder.steps, want)
		}
	}
	if recorder.closeCalls != 0 {
		t.Fatal("accepted channel was closed")
	}
	if recorder.device != 7 || recorder.mtu != 990 {
		t.Fatalf("accept args = device %d mtu %d, want 7/990", recorder.device, recorder.mtu)
	}
}

func TestRunIncomingFlowClosedRejectsBeforeDevice(t *testing.T) {
	var recorder flowRecorder
	_, err := RunIncomingFlow(recorder.flow(func(flow *IncomingFlow) {
		flow.Closed = func() bool {
			recorder.steps = append(recorder.steps, "closed")
			return true
		}
	}))
	if !errors.Is(err, ErrBridgeClosed) {
		t.Fatalf("error = %v, want ErrBridgeClosed", err)
	}
	if recorder.saw("device") || recorder.saw("bonded") || recorder.saw("accept") {
		t.Fatalf("closed flow touched the device or accepted: %v", recorder.steps)
	}
	if recorder.closeCalls != 1 {
		t.Fatalf("close calls = %d, want 1", recorder.closeCalls)
	}
}

func TestRunIncomingFlowUnbondedNeverAccepts(t *testing.T) {
	var recorder flowRecorder
	_, err := RunIncomingFlow(recorder.flow(func(flow *IncomingFlow) {
		flow.Bonded = func(uintptr) bool {
			recorder.steps = append(recorder.steps, "bonded")
			return false
		}
	}))
	if !errors.Is(err, ErrIncomingUnbonded) {
		t.Fatalf("error = %v, want ErrIncomingUnbonded", err)
	}
	if recorder.saw("accept") {
		t.Fatalf("unbonded channel reached the data delegate: %v", recorder.steps)
	}
	if recorder.closeCalls != 1 {
		t.Fatalf("close calls = %d, want 1", recorder.closeCalls)
	}
}

func TestRunIncomingFlowInvalidAddressNeverBonds(t *testing.T) {
	var recorder flowRecorder
	_, err := RunIncomingFlow(recorder.flow(func(flow *IncomingFlow) {
		flow.Address = func(uintptr) (string, error) {
			recorder.steps = append(recorder.steps, "address")
			return "not-a-mac", nil
		}
	}))
	if !errors.Is(err, ErrIncomingNoDevice) {
		t.Fatalf("error = %v, want ErrIncomingNoDevice", err)
	}
	if recorder.saw("bonded") || recorder.saw("accept") {
		t.Fatalf("invalid address reached bond/accept: %v", recorder.steps)
	}
}

func TestRunIncomingFlowDuplicateClaims(t *testing.T) {
	tests := []struct {
		name      string
		result    ClaimResult
		wantError error
		wantClose bool
	}{
		{name: "same channel is ignored", result: ClaimSameChannel},
		{name: "superseded is closed", result: ClaimSuperseded, wantError: ErrIncomingDuplicate, wantClose: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var recorder flowRecorder
			_, err := RunIncomingFlow(recorder.flow(func(flow *IncomingFlow) {
				flow.Claim = func(string, uintptr) ClaimResult {
					recorder.steps = append(recorder.steps, "claim")
					return tt.result
				}
			}))
			if tt.wantError != nil {
				if !errors.Is(err, tt.wantError) {
					t.Fatalf("error = %v, want %v", err, tt.wantError)
				}
			} else if err != nil {
				t.Fatalf("error = %v, want nil", err)
			}
			if recorder.saw("accept") {
				t.Fatalf("duplicate channel was accepted: %v", recorder.steps)
			}
			if got := recorder.closeCalls == 1; got != tt.wantClose {
				t.Fatalf("closed = %v, want %v (%v)", got, tt.wantClose, recorder.steps)
			}
			if tt.result == ClaimSameChannel && recorder.saw("release") {
				t.Fatal("same-channel duplicate released the live claim")
			}
		})
	}
}

func TestRunIncomingFlowReleasesClaimOnFailure(t *testing.T) {
	acceptErr := errors.New("attach failed")
	tests := []struct {
		name     string
		override func(*flowRecorder, *IncomingFlow)
	}{
		{
			name: "mtu",
			override: func(recorder *flowRecorder, flow *IncomingFlow) {
				flow.MTU = func() (int, error) {
					recorder.steps = append(recorder.steps, "mtu")
					return 0, errors.New("no mtu")
				}
			},
		},
		{
			name: "accept",
			override: func(recorder *flowRecorder, flow *IncomingFlow) {
				flow.Accept = func(string, uintptr, int) error {
					recorder.steps = append(recorder.steps, "accept")
					return acceptErr
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var recorder flowRecorder
			flow := recorder.flow(nil)
			tt.override(&recorder, &flow)
			if _, err := RunIncomingFlow(flow); err == nil {
				t.Fatal("flow succeeded despite the injected failure")
			}
			if !recorder.saw("release") || recorder.closeCalls != 1 {
				t.Fatalf("failure did not release and close: %v", recorder.steps)
			}
			if recorder.releaseID != 42 {
				t.Fatalf("released channel %d, want 42", recorder.releaseID)
			}
		})
	}
}
