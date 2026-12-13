package sftp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/log"
	"golang.org/x/crypto/ssh"
)

func TestBuildSSHFSArgsRequiresKnownHosts(t *testing.T) {
	body := validBody()
	if _, err := buildSSHFSArgs(body, "/x", "/mnt/kcd", "", 1000, 1000, 15, 3, nil, false); err == nil {
		t.Fatal("buildSSHFSArgs accepted empty known-hosts path, want verification required")
	}
}

func TestBuildSSHFSArgsStrictHostKeyChecking(t *testing.T) {
	args, err := buildSSHFSArgs(validBody(), "/x", "/mnt/kcd", "/state/sftp_known_hosts/dev1", 1000, 1000, 15, 3, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !containsPair(args, "StrictHostKeyChecking=yes") {
		t.Errorf("args missing StrictHostKeyChecking=yes: %q", args)
	}
	if !containsPair(args, "UserKnownHostsFile=/state/sftp_known_hosts/dev1") {
		t.Errorf("args missing per-device UserKnownHostsFile: %q", args)
	}
	for _, a := range args {
		if a == "StrictHostKeyChecking=no" || a == "UserKnownHostsFile=/dev/null" {
			t.Errorf("args disable host-key verification: %q", args)
		}
	}
}

func TestBuildSSHFSArgsFiltersHostKeyExtraOpts(t *testing.T) {
	extras := []string{"StrictHostKeyChecking=no", "UserKnownHostsFile=/tmp/evil", "GlobalKnownHostsFile=/tmp/evil", "rw"}
	args, err := buildSSHFSArgs(validBody(), "/x", "/mnt/kcd", "/state/sftp_known_hosts/dev1", 1000, 1000, 15, 3, extras, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range args {
		if a == "StrictHostKeyChecking=no" || strings.Contains(a, "/tmp/evil") {
			t.Errorf("operator host-key override leaked into args: %q", args)
		}
	}
	if !containsPair(args, "rw") {
		t.Errorf("non-host-key operator opt rw dropped: %q", args)
	}
	if !containsPair(args, "StrictHostKeyChecking=yes") {
		t.Errorf("strict checking lost after filtering: %q", args)
	}
}

func sshfsTestBody(addr net.Addr, password string) SftpBody {
	port := strconv.Itoa(addr.(*net.TCPAddr).Port)
	return SftpBody{
		IP:       "127.0.0.1",
		Port:     json.Number(port),
		User:     "phone",
		Password: password,
		Path:     "/storage/emulated/0",
	}
}

func newSSHFSHostKeyPlugin(t *testing.T) *SftpPlugin {
	t.Helper()
	p := NewSftpPlugin(config.SFTPConfig{MountDir: t.TempDir()}, nil, log.NewTest(t))
	p.hostKeys = newHostKeyStore(filepath.Join(t.TempDir(), hostKeyStoreFilename))
	return p
}

func TestPrepareSSHFSHostKeyEnrollsAfterAuth(t *testing.T) {
	server, signer := startTestSFTPServer(t)
	p := newSSHFSHostKeyPlugin(t)
	body := sshfsTestBody(server.listener.Addr(), testSFTPPassword)

	path, err := p.prepareSSHFSHostKey(context.Background(), "dev1", body)
	if err != nil {
		t.Fatalf("prepareSSHFSHostKey: %v", err)
	}
	pin, ok, err := p.hostKeys.pin("dev1")
	if err != nil || !ok {
		t.Fatalf("pin after enroll: ok=%v err=%v", ok, err)
	}
	if want := ssh.FingerprintSHA256(signer.PublicKey()); pin.Fingerprint != want {
		t.Errorf("pin fingerprint = %q, want %q", pin.Fingerprint, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	b64 := base64.StdEncoding.EncodeToString(signer.PublicKey().Marshal())
	if !strings.Contains(content, "127.0.0.1 "+signer.PublicKey().Type()+" "+b64) {
		t.Errorf("known-hosts missing plain entry: %q", content)
	}
	port := body.Port.String()
	if !strings.Contains(content, "[127.0.0.1]:"+port+" "+signer.PublicKey().Type()+" "+b64) {
		t.Errorf("known-hosts missing bracketed entry: %q", content)
	}
}

func TestPrepareSSHFSHostKeyNoEnrollOnAuthFailure(t *testing.T) {
	server, _ := startTestSFTPServer(t)
	p := newSSHFSHostKeyPlugin(t)
	body := sshfsTestBody(server.listener.Addr(), "wrong-password")

	if _, err := p.prepareSSHFSHostKey(context.Background(), "dev1", body); err == nil {
		t.Fatal("prepareSSHFSHostKey succeeded with wrong password")
	}
	if _, ok, err := p.hostKeys.pin("dev1"); err != nil || ok {
		t.Fatalf("pin after failed auth: ok=%v err=%v, want no pin", ok, err)
	}
}

func TestPrepareSSHFSHostKeyRejectsChangedKey(t *testing.T) {
	server1, _ := startTestSFTPServer(t)
	p := newSSHFSHostKeyPlugin(t)
	if _, err := p.prepareSSHFSHostKey(context.Background(), "dev1", sshfsTestBody(server1.listener.Addr(), testSFTPPassword)); err != nil {
		t.Fatalf("first enroll: %v", err)
	}

	server2, _ := startTestSFTPServer(t)
	_, err := p.prepareSSHFSHostKey(context.Background(), "dev1", sshfsTestBody(server2.listener.Addr(), testSFTPPassword))
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("changed-key error = %v, want host key changed", err)
	}
	// The original pin is still the enrolled one.
	pin, ok, err := p.hostKeys.pin("dev1")
	if err != nil || !ok {
		t.Fatalf("pin after mismatch: ok=%v err=%v", ok, err)
	}
	if pin.Fingerprint == "" {
		t.Error("pin fingerprint empty after mismatch")
	}
}

func TestForgetDeviceRemovesSSHFSKnownHosts(t *testing.T) {
	server, _ := startTestSFTPServer(t)
	p := newSSHFSHostKeyPlugin(t)
	path, err := p.prepareSSHFSHostKey(context.Background(), "dev1", sshfsTestBody(server.listener.Addr(), testSFTPPassword))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("known-hosts file missing before forget: %v", err)
	}
	if err := p.ForgetDevice("dev1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("known-hosts file still present after ForgetDevice: %v", err)
	}
	if _, ok, err := p.hostKeys.pin("dev1"); err != nil || ok {
		t.Errorf("pin after ForgetDevice: ok=%v err=%v, want removed", ok, err)
	}
}
