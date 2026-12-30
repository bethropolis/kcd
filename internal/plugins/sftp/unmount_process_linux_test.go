//go:build linux

package sftp

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestMatchSSHFSCmdline(t *testing.T) {
	const mount = "/run/user/1000/kcd/mnt/kcd-sftp-dev1"
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{"exact sshfs mount", []string{"sshfs", "user@host:/data", mount}, true},
		{"absolute sshfs path", []string{"/usr/bin/sshfs", "user@host:/data", mount}, true},
		{"other device mount is not a substring match", []string{"sshfs", "user@host:/data", mount + "0"}, false},
		{"unrelated process mentioning both strings", []string{"bash", "-c", "echo sshfs " + mount}, false},
		{"sshfs for another mount point", []string{"sshfs", "user@host:/data", "/run/user/1000/kcd/mnt/kcd-sftp-dev2"}, false},
		{"no mountpoint argument", []string{"sshfs", "user@host:/data"}, false},
		{"empty", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var cmdline []byte
			for _, arg := range tc.args {
				cmdline = append(cmdline, arg...)
				cmdline = append(cmdline, 0)
			}
			if got := matchSSHFSCmdline(cmdline, mount); got != tc.want {
				t.Errorf("matchSSHFSCmdline(%q) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestWaitProcessExit(t *testing.T) {
	if waitProcessExit(os.Getpid(), 200*time.Millisecond) {
		t.Fatal("live process reported exited")
	}
	cmd := exec.CommandContext(context.Background(), "sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skipf("sleep unavailable: %v", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if !waitProcessExit(pid, 2*time.Second) {
		t.Fatal("reaped process not reported exited")
	}
}
