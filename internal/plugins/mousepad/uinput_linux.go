//go:build linux

package mousepad

import (
	"encoding/binary"

	"errors"
	"fmt"
	"github.com/bendahl/uinput"
	"net"
	"os"
	"syscall"
	"time"
)

const (
	evSyn     = 0x00
	evRel     = 0x02
	relX      = 0x00
	relY      = 0x01
	synReport = 0
)

const ydotoolWriteTimeout = 500 * time.Millisecond

type linuxInputEvent struct {
	Time  syscall.Timeval
	Type  uint16
	Code  uint16
	Value int32
}

func findYdotoolSocket() string {
	if s := os.Getenv("YDOTOOL_SOCKET"); s != "" {
		return s
	}
	uid := os.Getuid()
	userSock := fmt.Sprintf("/run/user/%d/.ydotool_socket", uid)
	if _, err := os.Stat(userSock); err == nil {
		return userSock
	}
	if _, err := os.Stat("/tmp/.ydotool_socket"); err == nil {
		return "/tmp/.ydotool_socket"
	}
	return ""
}

func (p *MousepadPlugin) sendYdotoolSocketMove(dx, dy int32) error {
	p.ydotoolMu.Lock()
	defer p.ydotoolMu.Unlock()

	if p.ydotoolConn == nil {
		sock := findYdotoolSocket()
		if sock == "" {
			return errors.New("ydotool socket not found")
		}
		d := net.Dialer{Timeout: 500 * time.Millisecond}
		conn, err := d.DialContext(p.ctx, "unix", sock)
		if err != nil {
			return err
		}
		p.ydotoolConn = conn
	}

	events := [3]linuxInputEvent{
		{Type: evRel, Code: relX, Value: dx},
		{Type: evRel, Code: relY, Value: dy},
		{Type: evSyn, Code: synReport, Value: 0},
	}

	// Bound the write like the dial: a wedged ydotool daemon must not pin
	// the worker (and with it Close) forever.
	_ = p.ydotoolConn.SetWriteDeadline(time.Now().Add(ydotoolWriteTimeout))
	if err := binary.Write(p.ydotoolConn, binary.LittleEndian, events); err != nil {
		_ = p.ydotoolConn.Close()
		p.ydotoolConn = nil
		return err
	}
	return nil
}

func (p *MousepadPlugin) initUinput() error {
	m, err := uinput.CreateMouse("/dev/uinput", []byte("kcd-mouse"))
	if err != nil {
		return fmt.Errorf("create mouse: %w", err)
	}
	p.mouse = m

	k, err := uinput.CreateKeyboard("/dev/uinput", []byte("kcd-keyboard"))
	if err != nil {
		m.Close()
		return fmt.Errorf("create keyboard: %w", err)
	}
	p.keyboard = k

	return nil
}
