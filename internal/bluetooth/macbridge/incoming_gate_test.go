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

func TestPowerTransitionsAreTypedUnsupported(t *testing.T) {
	if PowerTransitionsSupported() {
		t.Fatal("power transitions must not be reported as supported without native evidence")
	}
	if err := PowerTransitionSupport(); !errors.Is(err, ErrPowerWatchUnsupported) {
		t.Fatalf("PowerTransitionSupport() = %v, want ErrPowerWatchUnsupported", err)
	}
}
