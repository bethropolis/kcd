package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDaemonConfigBootstrapsMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "kcd.toml")
	cfg, created, err := loadDaemonConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("daemon did not create a missing config")
	}
	if cfg.ConfigPath != path {
		t.Fatalf("ConfigPath = %q, want %q", cfg.ConfigPath, path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file not created: %v", err)
	}
}

func TestLoadDaemonConfigPreservesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kcd.toml")
	original := "# hand written\ndevice_name = 'legacy'\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, created, err := loadDaemonConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("daemon reported creating an existing config")
	}
	if cfg.DeviceName != "legacy" {
		t.Fatalf("DeviceName = %q, want legacy", cfg.DeviceName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("daemon rewrote the existing config: %q", data)
	}
}
