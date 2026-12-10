package testutil

import (
	"os"
	"runtime"
	"testing"
)

// ShortTempDir creates a temporary directory with a short path for Unix socket tests.
func ShortTempDir(t testing.TB) string {
	t.Helper()
	root := os.TempDir()
	if runtime.GOOS == "darwin" {
		root = "/tmp"
	}
	dir, err := os.MkdirTemp(root, "kcd-")
	if err != nil {
		t.Fatalf("create short temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
