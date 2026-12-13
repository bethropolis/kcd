package sftp

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"golang.org/x/crypto/ssh"
)

// sshfsHostKeyProbeTimeout bounds the pre-mount SSH authentication used to
// verify/enroll the phone's host key before sshfs is allowed to connect.
const sshfsHostKeyProbeTimeout = 15 * time.Second

// knownHostsPath is the per-device known-hosts file materialized from the
// pinned host key for one sshfs mount. It sits next to the pin store so
// tests (which point the store at a temp dir) never touch real state.
func (s *hostKeyStore) knownHostsPath(deviceID string) (string, error) {
	if deviceID == "" || strings.ContainsAny(deviceID, "/\\") {
		return "", fmt.Errorf("sftp: refusing sshfs known-hosts path for unsafe device ID %q", deviceID)
	}
	return filepath.Join(filepath.Dir(s.path), "sftp_known_hosts", deviceID), nil
}

// prepareSSHFSHostKey authenticates to the phone once, verifies or enrolls
// its host key against the pin store, and writes the per-device known-hosts
// file sshfs will enforce. Authentication happens here — before sshfs sees
// the password — so a mismatched host key aborts before any credential is
// sent to it, and a failed-auth attempt cannot poison the pin.
func (p *SftpPlugin) prepareSSHFSHostKey(ctx context.Context, deviceID string, body SftpBody) (string, error) {
	port, err := validateSFTPCredentials(body)
	if err != nil {
		return "", err
	}
	auth := p.sshAuthenticate
	if auth == nil {
		auth = p.authenticateSSHHostKey
	}
	if err := auth(ctx, deviceID, body); err != nil {
		return "", err
	}
	pin, ok, err := p.hostKeyPins().pin(deviceID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("sftp: SSH host key for device %s was not pinned after authentication", deviceID)
	}
	path, err := p.hostKeyPins().knownHostsPath(deviceID)
	if err != nil {
		return "", err
	}
	if err := writeSSHFSKnownHosts(path, body.IP, port, pin); err != nil {
		return "", err
	}
	return path, nil
}

// authenticateSSHHostKey dials the phone's SSH server with password auth.
// The host-key callback runs the same authorize/commit contract as the
// native client: a saved pin is compared before the password is sent, and
// a first-use key is persisted only after authentication succeeds.
func (p *SftpPlugin) authenticateSSHHostKey(ctx context.Context, deviceID string, body SftpBody) error {
	port, err := validateSFTPCredentials(body)
	if err != nil {
		return err
	}
	address := net.JoinHostPort(body.IP, strconv.Itoa(port))
	ctx, cancel := context.WithTimeout(ctx, sshfsHostKeyProbeTimeout)
	defer cancel()

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("sftp: dial phone SSH server for host-key check: %w", err)
	}
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })

	var commitPin func() error
	var enrolled bool
	var fingerprint string
	sshConfig := &ssh.ClientConfig{
		User:    body.User,
		Auth:    []ssh.AuthMethod{ssh.Password(body.Password)},
		Timeout: sshConnectTimeout,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fingerprint = ssh.FingerprintSHA256(key)
			commit, isNew, err := p.hostKeyPins().authorize(deviceID, key)
			if err != nil {
				return err
			}
			commitPin = commit
			enrolled = isNew
			return nil
		},
	}
	clientConn, channels, requests, err := ssh.NewClientConn(conn, address, sshConfig)
	if err != nil {
		stopClose()
		_ = conn.Close()
		return fmt.Errorf("sftp: SSH host-key authentication: %w", err)
	}
	sshClient := ssh.NewClient(clientConn, channels, requests)
	_ = sshClient.Close()
	stopClose()

	if commitPin != nil {
		if err := commitPin(); err != nil {
			return fmt.Errorf("sftp: persist SSH host key: %w", err)
		}
	}
	if enrolled {
		p.logger.Info("sftp: pinned SSH host key for device",
			log.String("device_id", deviceID),
			log.String("host_key_fp", fingerprint),
		)
	}
	return nil
}

// writeSSHFSKnownHosts writes the pinned key for the dialed host in both
// plain and [host]:port forms; ssh matches either, and the phone's port is
// ephemeral, so the file is rewritten per mount.
func writeSSHFSKnownHosts(path, host string, port int, pin hostKeyPin) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("sftp: create sshfs known-hosts directory %s: %w", dir, err)
	}
	entry := pin.KeyType + " " + pin.PublicKey
	content := host + " " + entry + "\n" +
		"[" + host + "]:" + strconv.Itoa(port) + " " + entry + "\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		return fmt.Errorf("sftp: write sshfs known-hosts file: %w", err)
	}
	return nil
}
