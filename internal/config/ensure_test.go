package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureFileCreatesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "kcd.toml")

	created, err := EnsureFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("EnsureFile reported an existing file for a missing path")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %o, want 600", info.Mode().Perm())
	}
	parent, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if parent.Mode().Perm() != 0o700 {
		t.Errorf("parent mode = %o, want 700", parent.Mode().Perm())
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("reload created config: %v", err)
	}
	if cfg.ConfigVersion != 1 || cfg.TCPPort != Defaults().TCPPort || cfg.Bluetooth.Enabled {
		t.Fatalf("reloaded defaults = version %d, tcp_port %d, bluetooth %v", cfg.ConfigVersion, cfg.TCPPort, cfg.Bluetooth.Enabled)
	}

	again, err := EnsureFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if again {
		t.Fatal("EnsureFile rewrote an existing config")
	}
}

func TestEnsureFilePreservesExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kcd.toml")
	original := "# keep this comment\ndevice_name = 'legacy'\n[bluetooth]\nenabled = true\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	created, err := EnsureFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("EnsureFile reported creating an existing file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("config changed:\n got %q\nwant %q", data, original)
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".tmp-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}
}
