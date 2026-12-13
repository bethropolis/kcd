package daemon

import (
	"context"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
)

func TestRunReturnsInvalidConfigInsteadOfExiting(t *testing.T) {
	cfg := config.Defaults()
	cfg.DeviceName = "!!!"
	err := Run(context.Background(), cfg)
	if err == nil {
		t.Fatal("Run with invalid config returned nil error")
	}
	if !strings.Contains(err.Error(), "invalid configuration") {
		t.Fatalf("error = %q, want invalid configuration", err)
	}
}
