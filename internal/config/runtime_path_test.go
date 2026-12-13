package config

import (
	"path/filepath"
	"testing"
)

func TestRuntimeBase(t *testing.T) {
	tests := []struct {
		name, goos, xdg, home string
		uid                   int
		want                  string
	}{
		{name: "XDG takes precedence on macOS", goos: "darwin", xdg: "/run/user/7", home: "/Users/test", uid: 7, want: "/run/user/7"},
		{name: "macOS fallback", goos: "darwin", home: "/Users/test", uid: 7, want: filepath.Join("/Users/test", "Library", "Caches", "kcd-run")},
		{name: "Linux fallback", goos: "linux", home: "/home/test", uid: 7, want: "/run/user/7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := runtimeBase(tt.goos, tt.xdg, tt.home, tt.uid); got != tt.want {
				t.Fatalf("runtimeBase() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDefaultOpenerFor(t *testing.T) {
	for _, tt := range []struct{ goos, want string }{
		{goos: "darwin", want: "open"},
		{goos: "linux", want: "xdg-open"},
	} {
		if got := defaultOpenerFor(tt.goos); got != tt.want {
			t.Errorf("defaultOpenerFor(%q) = %q, want %q", tt.goos, got, tt.want)
		}
	}
}
