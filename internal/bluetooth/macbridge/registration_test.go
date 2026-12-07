package macbridge

import (
	"errors"
	"testing"
)

func TestRegistrationLifecycle(t *testing.T) {
	var registration Registration
	if registration.Registered() || registration.Incoming() {
		t.Fatal("registration reports active before Register")
	}
	if err := registration.Register(true); err != nil {
		t.Fatal(err)
	}
	if !registration.Registered() || !registration.Incoming() {
		t.Fatal("registration did not record the published state")
	}
	// Idempotent re-registration must not add a second publication.
	if err := registration.Register(true); err != nil {
		t.Fatal(err)
	}
	registration.Unregister()
	registration.Unregister()
	if registration.Registered() || registration.Incoming() {
		t.Fatal("Unregister did not clear the state")
	}
	if err := registration.Register(false); err != nil {
		t.Fatal(err)
	}
	registration.Close()
	registration.Close()
	if registration.Registered() || registration.Incoming() {
		t.Fatal("Close did not clear the state")
	}
	if err := registration.Register(true); !errors.Is(err, ErrBridgeClosed) {
		t.Fatalf("Register after Close = %v, want ErrBridgeClosed", err)
	}
}
