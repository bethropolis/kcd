package macbridge

import (
	"errors"
	"testing"
)

func TestIncomingGateFailsClosedByDefault(t *testing.T) {
	if IncomingSupportVerified {
		t.Fatal("the production incoming path must stay disabled until native evidence exists")
	}
	if err := incomingGate(IncomingSupportVerified); !errors.Is(err, ErrIncomingUnverified) {
		t.Fatalf("incomingGate(false) = %v, want ErrIncomingUnverified", err)
	}
	if err := incomingGate(true); err != nil {
		t.Fatalf("incomingGate(true) = %v, want nil", err)
	}
}

func TestPowerTransitionsAreSupported(t *testing.T) {
	// The IOBluetoothHostController powered-on/off notification source was
	// verified on hardware (see lifecycle.go), so the gate is open.
	if !PowerTransitionsSupported() {
		t.Fatal("power transitions must be reported as supported after native verification")
	}
	if err := PowerTransitionSupport(); err != nil {
		t.Fatalf("PowerTransitionSupport() = %v, want nil", err)
	}
}
