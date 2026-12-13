//go:build darwin

package sftp

import "testing"

func TestIsFuseFilesystemDarwin(t *testing.T) {
	for _, fsType := range []string{"macfuse", "macfuse_sshfs", "osxfuse", "fuse.sshfs"} {
		if !isFuseFilesystem(fsType) {
			t.Errorf("isFuseFilesystem(%q) = false, want true", fsType)
		}
	}
	for _, fsType := range []string{"apfs", "nfs", "autofs", "devfs"} {
		if isFuseFilesystem(fsType) {
			t.Errorf("isFuseFilesystem(%q) = true, want false", fsType)
		}
	}
}

func TestSSHFSHintDarwin(t *testing.T) {
	for _, input := range []string{"Operation not permitted", "macFUSE extension unavailable"} {
		hint := sshfsHintForOS("darwin", input)
		if hint == "" || !contains(hint, "Privacy & Security") {
			t.Errorf("sshfsHintForOS(%q) = %q, want macFUSE approval guidance", input, hint)
		}
		if contains(hint, "/etc/fuse.conf") {
			t.Errorf("macOS hint contains Linux config path: %q", hint)
		}
	}
}

func TestParseSSHFSPIDDarwin(t *testing.T) {
	const mountPoint = "/Users/test/My Mount/kcd-sftp-device"
	processes := "" +
		"  11 /usr/bin/ssh other-host /Users/test/My Mount/kcd-sftp-device-old\n" +
		"  12 /usr/bin/cat /Users/test/My Mount/kcd-sftp-device\n" +
		"  13 /opt/homebrew/bin/sshfs u@phone:/storage /Users/test/My Mount/kcd-sftp-device -o reconnect\n"
	pid, err := parseSSHFSPID(processes, mountPoint)
	if err != nil {
		t.Fatal(err)
	}
	if pid != 13 {
		t.Fatalf("pid = %d, want 13", pid)
	}
}

func TestParseSSHFSPIDDarwinRequiresExactMountArgument(t *testing.T) {
	_, err := parseSSHFSPID("  22 /opt/homebrew/bin/sshfs u@phone:/storage /tmp/mount-extra\n", "/tmp/mount")
	if err == nil {
		t.Fatal("matched a path that only has the mount path as a prefix")
	}
}

func contains(value, fragment string) bool {
	for i := 0; i+len(fragment) <= len(value); i++ {
		if value[i:i+len(fragment)] == fragment {
			return true
		}
	}
	return false
}
