package sftp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const sshConnectTimeout = 8 * time.Second

type sftpConnection struct {
	ssh         *ssh.Client
	client      *sftp.Client
	fingerprint string
}

// hostKeyAuthorizer checks a presented host key against saved trust. When no
// pin exists yet it returns a commit function with enrolled=true; the caller
// must invoke commit only after authentication succeeds, never during the
// handshake callback itself.
type hostKeyAuthorizer interface {
	authorize(deviceID string, key ssh.PublicKey) (commit func() error, enrolled bool, err error)
}

// hostKeyCallbackAuthorizer adapts a plain ssh.HostKeyCallback (used in
// tests) to the authorizer contract; its commit is a no-op because a fixed
// callback has nothing to persist.
type hostKeyCallbackAuthorizer struct {
	callback ssh.HostKeyCallback
}

func (a hostKeyCallbackAuthorizer) authorize(_ string, key ssh.PublicKey) (func() error, bool, error) {
	if err := a.callback("", nil, key); err != nil {
		return nil, false, err
	}
	return func() error { return nil }, false, nil
}

type sftpSession struct {
	ctx         context.Context
	cancel      context.CancelFunc
	deviceID    string
	body        SftpBody
	authorizer  hostKeyAuthorizer
	keepalive   time.Duration
	missedPings int
	logger      log.Logger
	mu          sync.RWMutex
	connection  *sftpConnection
	done        chan struct{}
}

func validateSFTPCredentials(body SftpBody) (int, error) {
	if !sshUserPattern.MatchString(body.User) || len(body.User) > 64 {
		return 0, fmt.Errorf("sftp: refusing suspicious ssh user %q", body.User)
	}
	if body.IP == "" || strings.HasPrefix(body.IP, "-") {
		return 0, fmt.Errorf("sftp: refusing suspicious ssh host %q", body.IP)
	}
	if net.ParseIP(body.IP) == nil && (!sshHostPattern.MatchString(body.IP) || len(body.IP) > 253) {
		return 0, fmt.Errorf("sftp: refusing invalid ssh host %q", body.IP)
	}
	port, err := strconv.Atoi(strings.TrimSpace(body.Port.String()))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("sftp: refusing invalid ssh port %q", body.Port.String())
	}
	return port, nil
}

//nolint:unparam // missedPings varies only in the darwin mount caller.
func newSFTPSession(
	ctx context.Context,
	deviceID string,
	body SftpBody,
	authorizer hostKeyAuthorizer,
	keepalive time.Duration,
	missedPings int,
	logger log.Logger,
) (*sftpSession, error) {
	if authorizer == nil {
		return nil, errors.New("sftp: SSH host-key verification is required")
	}
	if missedPings < 1 {
		missedPings = 1
	}
	sessionCtx, cancel := context.WithCancel(ctx)
	s := &sftpSession{
		ctx:         sessionCtx,
		cancel:      cancel,
		deviceID:    deviceID,
		body:        body,
		authorizer:  authorizer,
		keepalive:   keepalive,
		missedPings: missedPings,
		logger:      logger,
		done:        make(chan struct{}),
	}
	connection, err := s.dial()
	if err != nil {
		cancel()
		return nil, err
	}
	s.connection = connection
	go s.maintain()
	return s, nil
}

func (s *sftpSession) dial() (*sftpConnection, error) {
	if s.body.Password == "" {
		return nil, errors.New("sftp: refusing empty ssh password")
	}
	port, err := validateSFTPCredentials(s.body)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(s.ctx, sshConnectTimeout)
	defer cancel()
	address := net.JoinHostPort(s.body.IP, strconv.Itoa(port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("sftp: dial phone SFTP server: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	var fingerprint string
	var commitPin func() error
	var enrolled bool
	config := &ssh.ClientConfig{
		User:    s.body.User,
		Auth:    []ssh.AuthMethod{ssh.Password(s.body.Password)},
		Timeout: sshConnectTimeout,
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			fingerprint = ssh.FingerprintSHA256(key)
			s.logger.Info("sftp: SSH host key received",
				log.String("device_id", s.deviceID),
				log.String("host_key_fp", fingerprint),
			)
			commit, isNew, err := s.authorizer.authorize(s.deviceID, key)
			if err != nil {
				return err
			}
			commitPin = commit
			enrolled = isNew
			return nil
		},
	}
	clientConn, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		stopClose()
		_ = conn.Close()
		return nil, fmt.Errorf("sftp: SSH handshake: %w", err)
	}
	sshClient := ssh.NewClient(clientConn, channels, requests)
	fileClient, err := sftp.NewClient(sshClient)
	if err != nil {
		stopClose()
		_ = sshClient.Close()
		return nil, fmt.Errorf("sftp: start SFTP subsystem: %w", err)
	}
	// Authentication and subsystem setup succeeded; only now may a
	// first-use key be persisted. A failed handshake above never reaches
	// this point, so a bad-password attempt cannot poison the pin.
	if commitPin != nil {
		if err := commitPin(); err != nil {
			stopClose()
			_ = fileClient.Close()
			_ = sshClient.Close()
			return nil, fmt.Errorf("sftp: persist SSH host key: %w", err)
		}
		if enrolled {
			s.logger.Info("sftp: pinned SSH host key for device",
				log.String("device_id", s.deviceID),
				log.String("host_key_fp", fingerprint),
			)
		}
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		stopClose()
		_ = fileClient.Close()
		_ = sshClient.Close()
		return nil, fmt.Errorf("sftp: clear handshake deadline: %w", err)
	}
	stopClose()
	return &sftpConnection{ssh: sshClient, client: fileClient, fingerprint: fingerprint}, nil
}

func (s *sftpSession) client() (*sftp.Client, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.connection == nil {
		return nil, errors.New("sftp: connection is reconnecting")
	}
	return s.connection.client, nil
}

func (s *sftpSession) HostKeyFingerprint() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.connection == nil {
		return ""
	}
	return s.connection.fingerprint
}

func (s *sftpSession) Close() error {
	s.cancel()
	s.mu.Lock()
	connection := s.connection
	s.connection = nil
	s.mu.Unlock()
	if connection != nil {
		_ = connection.client.Close()
		_ = connection.ssh.Close()
	}
	<-s.done
	return nil
}

func (s *sftpSession) maintain() {
	defer close(s.done)
	backoff := 250 * time.Millisecond
	for s.ctx.Err() == nil {
		s.mu.RLock()
		connection := s.connection
		s.mu.RUnlock()
		if connection == nil {
			select {
			case <-time.After(backoff):
			case <-s.ctx.Done():
				return
			}
			connection, err := s.dial()
			if err != nil {
				s.logger.Warn("sftp: reconnect failed", log.String("device_id", s.deviceID), log.Error(err))
				backoff = min(backoff*2, 30*time.Second)
				continue
			}
			s.mu.Lock()
			if s.ctx.Err() == nil && s.connection == nil {
				s.connection = connection
				s.mu.Unlock()
				s.logger.Info("sftp: reconnected", log.String("device_id", s.deviceID),
					log.String("host_key_fp", connection.fingerprint))
				backoff = 250 * time.Millisecond
				continue
			}
			s.mu.Unlock()
			_ = connection.client.Close()
			_ = connection.ssh.Close()
			continue
		}
		if err := s.monitorConnection(connection); err == nil {
			return
		}
		s.mu.Lock()
		if s.connection == connection {
			s.connection = nil
		}
		s.mu.Unlock()
		_ = connection.client.Close()
		_ = connection.ssh.Close()
	}
}

func (s *sftpSession) monitorConnection(connection *sftpConnection) error {
	waitDone := make(chan error, 1)
	go func() { waitDone <- connection.ssh.Wait() }()
	for {
		if s.keepalive <= 0 {
			select {
			case <-s.ctx.Done():
				return nil
			case err := <-waitDone:
				return err
			}
		}
		timer := time.NewTimer(s.keepalive)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return nil
		case err := <-waitDone:
			timer.Stop()
			return err
		case <-timer.C:
		}
		requestDone := make(chan error, 1)
		go func() {
			_, _, err := connection.ssh.SendRequest("keepalive@openssh.com", true, nil)
			requestDone <- err
		}()
		timeout := time.NewTimer(s.keepalive * time.Duration(s.missedPings))
		select {
		case <-s.ctx.Done():
			timeout.Stop()
			return nil
		case err := <-waitDone:
			timeout.Stop()
			return err
		case err := <-requestDone:
			timeout.Stop()
			if err != nil {
				return err
			}
		case <-timeout.C:
			return fmt.Errorf("SSH keepalive timed out after %s", s.keepalive*time.Duration(s.missedPings))
		}
	}
}
