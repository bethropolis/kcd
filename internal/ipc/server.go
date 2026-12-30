package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/netutil"
)

// Server handles listening for JSON IPC requests over a Unix socket.
type Server struct {
	path     string
	handler  *Handler
	logger   log.Logger
	readOnly bool
	// readDeadline, when positive, overrides ipcReadDeadline for the first
	// request line; it exists so tests can shorten that wait.
	readDeadline time.Duration

	lockFile   *os.File
	socketInfo os.FileInfo
	done       chan error
}

// NewReadOnlyServer creates a socket that rejects state-changing commands.
func NewReadOnlyServer(path string, handler *Handler, logger log.Logger) *Server {
	server := NewServer(path, handler, logger)
	server.readOnly = true
	return server
}

const (
	ipcReadDeadline      = 10 * time.Second
	ipcWriteDeadline     = 10 * time.Second
	ipcKeepAliveDeadline = 5 * time.Minute
	// maxIPCInFlightPerConn bounds pipelined keep-alive requests running
	// concurrently on one connection; the read loop backpressures beyond it.
	maxIPCInFlightPerConn = 8
	maxIPCLine            = 1 << 20
)

func (s *Server) requestReadDeadline() time.Duration {
	if s.readDeadline > 0 {
		return s.readDeadline
	}
	return ipcReadDeadline
}

var errIPCLineTooLong = errors.New("ipc request exceeds max line size")

// NewServer creates a new IPC server.
func NewServer(path string, handler *Handler, logger log.Logger) *Server {
	return &Server{
		path:    path,
		handler: handler,
		logger:  logger.With(log.String("component", "ipc")),
	}
}

// activatedListener adopts a systemd-passed Unix listener (fd 3+), or nil
// when not socket-activated. The fd is dup'd, so the *os.File is dropped.
func activatedListener() net.Listener {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return nil
	}
	n, err := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	if err != nil || n < 1 {
		return nil
	}
	f := os.NewFile(3, "kcd-socket-activated")
	if f == nil {
		return nil
	}
	l, err := net.FileListener(f)
	_ = f.Close()
	if err != nil {
		return nil
	}
	// Children (sshfs, notify-send, …) must not inherit the activation
	// environment and mistake it for sockets passed to them.
	_ = os.Unsetenv("LISTEN_PID")
	_ = os.Unsetenv("LISTEN_FDS")
	return l
}

func (s *Server) serve(ctx context.Context, l net.Listener, activated bool) error {
	defer s.cleanupSocket(activated)
	go func() {
		<-ctx.Done()
		l.Close()
	}()

	s.logger.Info("ipc server started",
		log.String("path", s.path),
		log.Bool("socket_activated", activated),
	)

	var acceptBackoff netutil.ErrorBackoff
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			s.logger.Warn("ipc socket accept error", log.Error(err))
			if !acceptBackoff.Wait(ctx) {
				return nil
			}
			continue
		}
		acceptBackoff.Reset()

		go s.handleConnection(conn)
	}
}

func (s *Server) handleConnection(conn net.Conn) {
	defer conn.Close()
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("panic in ipc handler", log.Any("recovered", r))
			s.writeResponse(conn, Err(CodeInternal, "internal error", nil))
		}
	}()
	reader := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(s.requestReadDeadline()))
	line, err := readIPCLine(reader)
	if err != nil {
		if errors.Is(err, errIPCLineTooLong) {
			s.writeResponse(conn, Err(CodeInvalidPayload, err.Error(), nil))
		}
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		s.writeResponse(conn, Err(CodeInvalidPayload, "malformed request", nil))
		return
	}
	if req.Command == CmdWatch {
		if s.readOnly && !watchIsReadOnly(req.Payload) {
			s.writeResponse(conn, Err(CodePermissionDenied, "read-only socket permits only non-opt-in watch events", nil))
			return
		}
		s.handleWatch(conn, req.Payload)
		return
	}

	keepAlive := false
	if req.Command == CmdHello {
		var payload HelloPayload
		if len(req.Payload) > 0 && json.Unmarshal(req.Payload, &payload) == nil {
			keepAlive = payload.KeepAlive
		}
	}
	var writeMu sync.Mutex
	write := func(request Request) {
		defer func() {
			if recover() != nil {
				s.writeResponseID(conn, Err(CodeInternal, "internal error", nil), request.ID, &writeMu)
			}
		}()
		if s.readOnly && !readOnlyCommand(request.Command) {
			s.writeResponseID(conn, Err(CodePermissionDenied, "command is not available on read-only socket", map[string]string{"command": request.Command}), request.ID, &writeMu)
			return
		}
		resp := s.handler.HandleRequest(request)
		if s.readOnly {
			resp = stripReadOnlySecrets(request.Command, resp)
		}
		s.writeResponseID(conn, resp, request.ID, &writeMu)
	}
	write(req)
	if !keepAlive {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(ipcKeepAliveDeadline))
	var workers sync.WaitGroup
	inFlight := make(chan struct{}, maxIPCInFlightPerConn)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(ipcKeepAliveDeadline))
		line, err = readIPCLine(reader)
		if err != nil {
			if errors.Is(err, errIPCLineTooLong) {
				s.writeResponseID(conn, Err(CodeInvalidPayload, err.Error(), nil), nil, &writeMu)
			}
			break
		}
		var next Request
		if err := json.Unmarshal(line, &next); err != nil {
			s.writeResponseID(conn, Err(CodeInvalidPayload, "malformed request", nil), nil, &writeMu)
			break
		}
		if next.Command == CmdWatch {
			s.writeResponseID(conn, Err(CodeNotSupported, "watch is not supported on keep-alive connections", nil), next.ID, &writeMu)
			continue
		}
		// Backpressure, not unbounded goroutines: a stalled client
		// pipelining slow commands must not exhaust server goroutines.
		inFlight <- struct{}{}
		workers.Add(1)
		go func(request Request) {
			defer workers.Done()
			defer func() { <-inFlight }()
			write(request)
		}(next)
	}
	workers.Wait()
}

// stripReadOnlySecrets removes secrets a read-only client must never
// receive from an allowed command's response. The watch snapshot strips
// verificationKey the same way (server_watch.go); the devices route
// shares SummarizeDevice with it, so it needs the same treatment here —
// the route itself does not know which socket served the request.
func stripReadOnlySecrets(command string, resp Response) Response {
	if command != CmdDevices || len(resp.Data) == 0 {
		return resp
	}
	var devices []DeviceSummary
	if json.Unmarshal(resp.Data, &devices) != nil {
		return resp
	}
	changed := false
	for i := range devices {
		if devices[i].VerificationKey != "" {
			devices[i].VerificationKey = ""
			changed = true
		}
	}
	if !changed {
		return resp
	}
	data, err := json.Marshal(devices)
	if err != nil {
		return resp
	}
	resp.Data = data
	return resp
}

func readOnlyCommand(command string) bool {
	switch command {
	case CmdHello, CmdDevices, CmdStatus, CmdBattery, CmdConnectivity, CmdMprisStatus:
		return true
	default:
		return false
	}
}

func watchIsReadOnly(payload []byte) bool {
	var request WatchPayload
	if len(payload) > 0 && json.Unmarshal(payload, &request) != nil {
		return false
	}
	// A handles claim can suppress daemon desktop popups, which is a mutation
	// an untrusted read-only reader must never be able to make.
	if len(request.Handles) > 0 {
		return false
	}
	// Naming any opt-in (content-bearing) type is refused on the read-only
	// socket: explicit naming must not become a bypass around the
	// unfiltered-subscriber protections.
	optIn := make(map[string]bool, len(events.OptInOnly()))
	for _, typ := range events.OptInOnly() {
		optIn[string(typ)] = true
	}
	for _, typ := range request.Events {
		if optIn[typ] {
			return false
		}
	}
	return true
}

func readIPCLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(line)+len(fragment) > maxIPCLine {
			return nil, fmt.Errorf("%w: limit %d bytes", errIPCLineTooLong, maxIPCLine)
		}
		line = append(line, fragment...)
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, err
	}
}

func (s *Server) writeResponse(conn net.Conn, res Response) {
	s.writeResponseID(conn, res, nil, nil)
}

func (s *Server) writeResponseID(conn net.Conn, res Response, id json.RawMessage, mu *sync.Mutex) {
	res.ID = id
	data, err := json.Marshal(res)
	if err != nil {
		return
	}
	data = append(data, '\n')
	if mu != nil {
		mu.Lock()
		defer mu.Unlock()
	}
	// A live-but-never-reading client must not pin the writer (and, on
	// keep-alive connections, every other writer queued on writeMu).
	_ = writeWithDeadline(conn, data, ipcWriteDeadline)
}

// writeWithDeadline writes with a bounded deadline, cleared afterwards so
// the connection's next writer starts clean.
func writeWithDeadline(conn net.Conn, data []byte, timeout time.Duration) error {
	_ = conn.SetWriteDeadline(time.Now().Add(timeout))
	_, err := conn.Write(data)
	_ = conn.SetWriteDeadline(time.Time{})
	return err
}
