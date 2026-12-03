package ipc

import (
	"strings"
	"testing"
)

func TestValidateSocketPath(t *testing.T) {
	short := strings.Repeat("x", maxUnixSocketPath)
	if err := validateSocketPath(short); err != nil {
		t.Fatalf("maximum-length path rejected: %v", err)
	}
	long := short + "x"
	if err := validateSocketPath(long); err == nil || !strings.Contains(err.Error(), "maximum is") {
		t.Fatalf("overlong path error = %v, want maximum-length explanation", err)
	}
}
