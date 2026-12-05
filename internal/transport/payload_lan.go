package transport

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

// LANPayloadLink implements PayloadLink over the existing TLS side-channel.
type LANPayloadLink struct {
	peerID        string
	expectedFP    string
	tlsConfig     *tls.Config
	logger        log.Logger
	options       SidechannelOptions
	acceptTimeout time.Duration
	ip            net.IP
}

// NewLANPayloadLink builds a payload link for a TLS TCP connection.
func NewLANPayloadLink(peerID, expectedFP string, ip net.IP, tlsConfig *tls.Config, logger log.Logger, options SidechannelOptions, acceptTimeout time.Duration) *LANPayloadLink {
	if acceptTimeout <= 0 {
		acceptTimeout = options.Timeout
	}
	return &LANPayloadLink{
		peerID:        peerID,
		expectedFP:    expectedFP,
		tlsConfig:     tlsConfig,
		logger:        logger,
		options:       options,
		acceptTimeout: acceptTimeout,
		ip:            ip,
	}
}

// PrepareSend binds a side-channel listener and returns its TCP port.
func (l *LANPayloadLink) PrepareSend(ctx context.Context, path string, size int64) (PayloadSender, error) {
	ln, port, err := ListenSidechannel(ctx, l.options.PortMin, l.options.PortMax)
	if err != nil {
		return nil, err
	}
	return &lanPayloadSender{
		link: l,
		ln:   ln,
		path: path,
		port: port,
	}, nil
}

// Receive downloads a LAN side-channel payload.
func (l *LANPayloadLink) Receive(ctx context.Context, info *protocol.TransferInfo, size int64, dest string, opts ReceiveOptions) (int64, error) {
	if info == nil || info.Port < 1 || info.Port > 65535 {
		return 0, fmt.Errorf("transport: invalid LAN payload transfer info")
	}
	if l.ip == nil {
		return 0, fmt.Errorf("transport: LAN payload link has no peer address")
	}
	if opts.Sidechannel.Timeout == 0 {
		opts.Sidechannel = l.options
	}
	return ReceiveToFile(ctx, l.ip, info.Port, size, dest, l.tlsConfig, l.expectedFP, l.logger, opts)
}

type lanPayloadSender struct {
	link *LANPayloadLink
	ln   net.Listener
	path string
	port int

	closeOnce sync.Once
	closeErr  error
}

func (s *lanPayloadSender) TransferInfo() *protocol.TransferInfo {
	return &protocol.TransferInfo{Port: s.port}
}

func (s *lanPayloadSender) Send(ctx context.Context, onProgress func(sent, total int64)) error {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = s.ln.Close()
		case <-done:
		}
	}()
	defer close(done)
	timeout := s.link.acceptTimeout
	if timeout <= 0 {
		timeout = defaultSetupTimeout
	}
	return AcceptAndSend(s.ln, s.path, s.link.tlsConfig, s.link.peerID, s.link.expectedFP, timeout, onProgress, s.link.logger, s.link.options.PortMin, s.link.options.PortMax, s.link.options)
}

func (s *lanPayloadSender) Close() error {
	s.closeOnce.Do(func() {
		if s.ln != nil {
			s.closeErr = s.ln.Close()
		}
	})
	return s.closeErr
}
