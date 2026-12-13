//go:build darwin

package macbridge

import (
	"io"
	"os"
	"strings"
	"testing"
)

// captureStderr redirects os.Stderr to a pipe for the duration of fn and
// returns everything written. The gate is restored afterwards.
func captureStderr(t *testing.T, enabled bool, fn func()) string {
	t.Helper()
	previousGate := stderrDiagnostics.Load()
	previousStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrDiagnostics.Store(enabled)
	os.Stderr = w
	fn()
	os.Stderr = previousStderr
	stderrDiagnostics.Store(previousGate)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return string(out)
}

func TestStderrDiagnosticsDisabledByDefault(t *testing.T) {
	out := captureStderr(t, false, func() {
		logCallback("cbTest")
		logRunLoopThreadID()
		logProcessIdentity()
	})
	if out != "" {
		t.Fatalf("disabled diagnostics wrote %q to stderr, want silence", out)
	}
}

func TestStderrDiagnosticsEnabledWrites(t *testing.T) {
	out := captureStderr(t, true, func() {
		logCallback("cbTest")
	})
	if !strings.Contains(out, "callback name=cbTest") {
		t.Fatalf("enabled diagnostics = %q, want a callback line", out)
	}
}
