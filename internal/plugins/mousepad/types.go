package mousepad

import (
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/sysexec"
)

type MousepadPlugin struct {
	logger     log.Logger
	exec       *sysexec.Exec
	cfg        config.MousepadConfig
	useYdotool bool
	useUinput  bool
	useNative  bool
	isWayland  bool

	nativeLeftHeld atomic.Bool
	leftHeld       atomic.Bool // non-native backends: a SingleHold is outstanding
	nativeFailLog  sync.Once

	xdotoolMu sync.Mutex
	xdotoolIn io.WriteCloser

	ydotoolMu   sync.Mutex
	ydotoolConn net.Conn

	mouse    mouseDevice
	keyboard keyboardDevice

	queueMu   sync.Mutex
	queue     []MousepadBody
	queueWake chan struct{}
	moveX     float64
	moveY     float64

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
}

var _ io.Closer = (*MousepadPlugin)(nil)

// mouseDevice and keyboardDevice are the uinput device surfaces the
// plugin uses. The Linux implementations come from bendahl/uinput behind
// build tags (uinput_linux.go); off Linux the fields stay nil.
type mouseDevice interface {
	Move(x, y int32) error
	LeftClick() error
	RightClick() error
	MiddleClick() error
	LeftPress() error
	LeftRelease() error
	Wheel(horizontal bool, delta int32) error
	Close() error
}

type keyboardDevice interface {
	KeyPress(key int) error
	KeyDown(key int) error
	KeyUp(key int) error
	Close() error
}

// MousepadBody represents the exact spec Android sends.
type MousepadBody struct {
	Dx          float64 `json:"dx"`
	Dy          float64 `json:"dy"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	SingleClick bool    `json:"singleclick"`
	DoubleClick bool    `json:"doubleclick"`
	MiddleClick bool    `json:"middleclick"`
	RightClick  bool    `json:"rightclick"`
	SingleHold  bool    `json:"singlehold"`
	SingleRel   bool    `json:"singlerelease"`
	Scroll      bool    `json:"scroll"`
	Key         string  `json:"key"`
	SpecialKey  int     `json:"specialKey"`
	Shift       bool    `json:"shift"`
	Ctrl        bool    `json:"ctrl"`
	Alt         bool    `json:"alt"`
	Super       bool    `json:"super"`
}
