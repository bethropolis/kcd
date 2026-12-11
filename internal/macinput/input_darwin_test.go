//go:build darwin

package macinput

import (
	"os"
	"testing"
)

// TestMacinputSmoke posts harmless no-op events (zero move, zero scroll,
// key release, empty text) to prove the purego bindings load and the
// signatures are ABI-sane on this machine. It is manual-only: synthetic
// events need the Accessibility permission, and CI must never post events.
func TestMacinputSmoke(t *testing.T) {
	if os.Getenv("KCD_MACINPUT_SMOKE") == "" {
		t.Skip("manual smoke test: set KCD_MACINPUT_SMOKE=1 on a Mac with Accessibility permission granted")
	}
	if err := MoveRelative(0, 0, false); err != nil {
		t.Fatalf("MoveRelative(0,0): %v", err)
	}
	if err := Scroll(0, 0); err != nil {
		t.Fatalf("Scroll(0,0): %v", err)
	}
	if err := Key(53, false, 0); err != nil { // Escape key-up
		t.Fatalf("Key(esc, up): %v", err)
	}
	if err := TypeText("", 0); err != nil {
		t.Fatalf("TypeText(empty): %v", err)
	}
}
