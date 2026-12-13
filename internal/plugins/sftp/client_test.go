package sftp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const testSFTPPassword = "test-only-password"

type testSFTPServer struct {
	listener net.Listener
	config   *ssh.ServerConfig
	root     string
	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	accepted chan struct{}
}

func startTestSFTPServer(t *testing.T) (*testSFTPServer, ssh.Signer) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(metadata ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if metadata.User() != "phone" || string(password) != testSFTPPassword {
			return nil, fmt.Errorf("invalid test credentials")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &testSFTPServer{
		listener: listener,
		config:   config,
		root:     t.TempDir(),
		conns:    make(map[net.Conn]struct{}),
		accepted: make(chan struct{}, 8),
	}
	t.Cleanup(func() { _ = listener.Close() })
	go server.serve()
	return server, signer
}

func (s *testSFTPServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		s.accepted <- struct{}{}
		go s.serveConn(conn)
	}
}

func (s *testSFTPServer) serveConn(conn net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()
	serverConn, chans, requests, err := ssh.NewServerConn(conn, s.config)
	if err != nil {
		return
	}
	defer serverConn.Close()
	go ssh.DiscardRequests(requests)
	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "unsupported channel")
			continue
		}
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		go func() {
			for request := range channelRequests {
				if request.Type != "subsystem" {
					_ = request.Reply(false, nil)
					continue
				}
				var payload struct{ Name string }
				if err := ssh.Unmarshal(request.Payload, &payload); err != nil || payload.Name != "sftp" {
					_ = request.Reply(false, nil)
					continue
				}
				_ = request.Reply(true, nil)
				server, err := sftp.NewServer(channel, sftp.WithServerWorkingDirectory(s.root))
				if err == nil {
					_ = server.Serve()
					_ = server.Close()
				}
				return
			}
		}()
	}
}

func (s *testSFTPServer) dropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn := range s.conns {
		_ = conn.Close()
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-tick.C:
		case <-timer.C:
			t.Fatal("timed out waiting for condition")
		}
	}
}

func TestSFTPSessionAuthenticatesAndReconnects(t *testing.T) {
	server, signer := startTestSFTPServer(t)
	body := SftpBody{IP: "127.0.0.1", Port: json.Number(fmt.Sprint(server.listener.Addr().(*net.TCPAddr).Port)), User: "phone", Password: testSFTPPassword}
	session, err := newSFTPSession(context.Background(), "test-device", body, hostKeyCallbackAuthorizer{callback: ssh.FixedHostKey(signer.PublicKey())}, 30*time.Millisecond, 2, log.NewTest(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	wantFingerprint := ssh.FingerprintSHA256(signer.PublicKey())
	if got := session.HostKeyFingerprint(); got != wantFingerprint {
		t.Fatalf("fingerprint = %q, want %q", got, wantFingerprint)
	}
	<-server.accepted
	client, err := session.client()
	if err != nil {
		t.Fatal(err)
	}
	file, err := client.Create("proof.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("streamed through SFTP")); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(server.root, "proof.txt")); err != nil {
		t.Fatalf("SFTP write did not reach server: %v", err)
	}
	server.dropConnections()
	select {
	case <-server.accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not reconnect")
	}
	waitFor(t, func() bool {
		if session.HostKeyFingerprint() != wantFingerprint {
			return false
		}
		client, err := session.client()
		if err != nil {
			return false
		}
		_, err = client.Stat("proof.txt")
		return err == nil
	})
}

func TestSFTPSessionRejectsUntrustedHostAndBadCredentials(t *testing.T) {
	server, signer := startTestSFTPServer(t)
	body := SftpBody{IP: "127.0.0.1", Port: json.Number(fmt.Sprint(server.listener.Addr().(*net.TCPAddr).Port)), User: "phone", Password: testSFTPPassword}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherSigner, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newSFTPSession(context.Background(), "device", body, hostKeyCallbackAuthorizer{callback: ssh.FixedHostKey(otherSigner.PublicKey())}, time.Second, 2, log.NewTest(t)); err == nil {
		t.Fatal("expected mismatched host key to fail")
	}
	bad := body
	bad.Password = "wrong"
	if _, err := newSFTPSession(context.Background(), "device", bad, hostKeyCallbackAuthorizer{callback: ssh.FixedHostKey(signer.PublicKey())}, time.Second, 2, log.NewTest(t)); err == nil {
		t.Fatal("expected bad password to fail")
	}
}

// A first-use key must not be persisted when password authentication fails:
// otherwise any host answering at the phone's address could poison the pin.
func TestSFTPSessionDoesNotPinHostKeyOnBadPassword(t *testing.T) {
	server, signer := startTestSFTPServer(t)
	port := json.Number(fmt.Sprint(server.listener.Addr().(*net.TCPAddr).Port))
	storePath := filepath.Join(t.TempDir(), "sftp_host_keys.json")
	store := newHostKeyStore(storePath)

	bad := SftpBody{IP: "127.0.0.1", Port: port, User: "phone", Password: "wrong"}
	if _, err := newSFTPSession(context.Background(), "device", bad, store, time.Second, 2, log.NewTest(t)); err == nil {
		t.Fatal("expected bad password to fail")
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Fatalf("bad-password attempt persisted a host-key pin: %v", err)
	}

	good := SftpBody{IP: "127.0.0.1", Port: port, User: "phone", Password: testSFTPPassword}
	session, err := newSFTPSession(context.Background(), "device", good, store, time.Second, 2, log.NewTest(t))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err := os.Stat(storePath); err != nil {
		t.Fatalf("successful auth did not persist the pin: %v", err)
	}
	_, enrolled, err := store.authorize("device", signer.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if enrolled {
		t.Fatal("pin was not enrolled by the successful session")
	}
}
