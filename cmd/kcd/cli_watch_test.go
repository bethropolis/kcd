package main

import (
	"os"
	"testing"
)

// clearScreenSequence is the seam for the terminal case, because a test
// runner's stdout is not a terminal.
func TestClearScreenSequence(t *testing.T) {
	if got := clearScreenSequence(true); got != "\033[2J\033[H" {
		t.Errorf("clearScreenSequence(true) = %q, want clear-and-home", got)
	}
	if got := clearScreenSequence(false); got != "" {
		t.Errorf("clearScreenSequence(false) = %q, want empty", got)
	}
}

// A pipe or a regular file is not a terminal, so no clear-screen bytes may
// reach captured output.
func TestStdoutIsTerminalNonTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer func() { _ = r.Close() }()
	defer func() { _ = w.Close() }()

	if stdoutIsTerminal(w) {
		t.Error("stdoutIsTerminal(pipe) = true, want false")
	}
	if got := clearScreenSequence(stdoutIsTerminal(w)); got != "" {
		t.Errorf("clear sequence for a pipe = %q, want empty", got)
	}

	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatalf("temp file: %v", err)
	}
	defer func() { _ = f.Close() }()
	if stdoutIsTerminal(f) {
		t.Error("stdoutIsTerminal(file) = true, want false")
	}
}
