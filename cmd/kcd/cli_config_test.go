package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
)

func TestInitConfigFileCreatesThenReportsPresent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "kcd.toml")

	var first bytes.Buffer
	if err := initConfigFile(path, &first); err != nil {
		t.Fatal(err)
	}
	if out := first.String(); !strings.Contains(out, "created default config at "+path) {
		t.Fatalf("first output = %q, want the created path", out)
	}
	created, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("created config is not loadable: %v", err)
	}

	var second bytes.Buffer
	if err := initConfigFile(path, &second); err != nil {
		t.Fatal(err)
	}
	if out := second.String(); !strings.Contains(out, "already present at "+path) {
		t.Fatalf("second output = %q, want already present", out)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(created, unchanged) {
		t.Fatal("config init rewrote an existing config")
	}
}
