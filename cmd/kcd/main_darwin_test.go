//go:build darwin

package main

import "testing"

func TestHasDaemonCommand(t *testing.T) {
	tests := []struct {
		args []string
		want bool
	}{
		{[]string{"daemon"}, true},
		{[]string{"--config", "/tmp/kcd.toml", "daemon"}, true},
		{[]string{"--instance", "test", "daemon"}, true},
		{[]string{"devices"}, false},
		{[]string{"--help"}, false},
		{[]string{"--", "daemon"}, false},
		{[]string{}, false},
	}
	for _, tc := range tests {
		if got := hasDaemonCommand(tc.args); got != tc.want {
			t.Errorf("hasDaemonCommand(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
