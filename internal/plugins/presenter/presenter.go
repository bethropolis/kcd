// Package presenter implements the KDE Connect presenter remote plugin,
// moving the cursor from phone gyroscope input; special keys live in mousepad.
package presenter

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/macinput"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/sysexec"
)

var _ plugin.Plugin = (*PresenterPlugin)(nil)

const (
	presenterCommandTimeout = 2 * time.Second
	maxScreenDimension      = 1 << 20
	// presenterMoveInterval coalesces sensor bursts while keeping pointer
	// updates near 60 per second.
	presenterMoveInterval = 16 * time.Millisecond
)

type screenBounds struct {
	left   int
	top    int
	right  int
	bottom int
}

func (b screenBounds) width() int  { return b.right - b.left }
func (b screenBounds) height() int { return b.bottom - b.top }
func (b screenBounds) point(x, y float64) (int, int) {
	return b.left + int(x*float64(max(b.width()-1, 0))),
		b.top + int(y*float64(max(b.height()-1, 0)))
}

// PresenterPlugin handles kdeconnect.presenter packets containing
// gyroscope-based pointer deltas (dx/dy) from the Android presenter remote.
type PresenterPlugin struct {
	logger    log.Logger
	exec      *sysexec.Exec
	goos      string
	backend   string
	useNative bool
	ctx       context.Context
	cancel    context.CancelFunc

	mu      sync.Mutex
	failLog sync.Once
	xPos    float64
	yPos    float64
	ratio   float64
	bounds  screenBounds

	moveCh chan struct{}
}

// PresenterBody is the payload of a kdeconnect.presenter packet.
type PresenterBody struct {
	Dx   *float64 `json:"dx,omitempty"`
	Dy   *float64 `json:"dy,omitempty"`
	Stop *bool    `json:"stop,omitempty"`
}

// presenterUseNative reports whether the native Core Graphics path applies:
// macOS only, for auto/native and the legacy cliclick name (which mousepad
// also maps to native input).
func presenterUseNative(goos, backend string) bool {
	if goos != "darwin" {
		return false
	}
	return backend == "auto" || backend == "native" || backend == "cliclick"
}

// NewPresenterPlugin creates a new presenter remote plugin.
func NewPresenterPlugin(logger log.Logger, cfg config.PresenterConfig, executors ...*sysexec.Exec) *PresenterPlugin {
	if cfg.Backend == "" {
		cfg.Backend = "auto"
	}
	ctx, cancel := context.WithCancel(context.Background())
	exec := sysexec.New(nil)
	if len(executors) > 0 && executors[0] != nil {
		exec = executors[0]
	}
	p := &PresenterPlugin{
		logger:  logger.With(log.String("plugin", "Presenter")),
		exec:    exec,
		goos:    runtime.GOOS,
		ctx:     ctx,
		cancel:  cancel,
		xPos:    0.5,
		yPos:    0.5,
		moveCh:  make(chan struct{}, 1),
		backend: cfg.Backend,
	}
	p.useNative = presenterUseNative(p.goos, cfg.Backend)
	if !p.useNative && cfg.Backend == "native" {
		p.logger.Warn("presenter: native backend is only available on macOS; using the platform default")
	}
	if p.useNative && cfg.Backend == "cliclick" {
		p.logger.Warn("presenter: legacy cliclick backend setting selects native macOS input")
	}
	p.detectScreen()
	go p.worker()
	return p
}

func (p *PresenterPlugin) detectScreen() {
	bounds, err := getScreenBounds(p.ctx, p.exec, p.goos)
	if err != nil {
		p.logger.Warn("presenter: screen size detection failed; using fallback bounds", log.Error(err))
		bounds = screenBounds{right: 1920, bottom: 1080}
	}
	p.mu.Lock()
	p.bounds = bounds
	p.ratio = float64(bounds.width()) / float64(bounds.height())
	p.mu.Unlock()
}

func (p *PresenterPlugin) Name() string            { return "Presenter" }
func (p *PresenterPlugin) Timeout() time.Duration  { return 2 * time.Second }
func (p *PresenterPlugin) IncomingTypes() []string { return []string{"kdeconnect.presenter"} }
func (p *PresenterPlugin) OutgoingTypes() []string { return nil }

func (p *PresenterPlugin) OnConnect(_ device.Peer)    {}
func (p *PresenterPlugin) OnDisconnect(_ device.Peer) {}

// Handle dispatches a presenter packet to the worker goroutine.
// It returns immediately as required by the plugin contract.
func (p *PresenterPlugin) Handle(_ context.Context, _ device.Peer, pkt *protocol.Packet) error {
	var body PresenterBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return fmt.Errorf("presenter: decode body: %w", err)
	}
	if body.Dx != nil && (math.IsNaN(*body.Dx) || math.IsInf(*body.Dx, 0)) {
		return fmt.Errorf("presenter: reject non-finite dx")
	}
	if body.Dy != nil && (math.IsNaN(*body.Dy) || math.IsInf(*body.Dy, 0)) {
		return fmt.Errorf("presenter: reject non-finite dy")
	}

	p.mu.Lock()
	if body.Stop != nil && *body.Stop {
		p.xPos = 0.5
		p.yPos = 0.5
	} else {
		if body.Dx != nil {
			p.xPos += *body.Dx
		}
		if body.Dy != nil {
			p.yPos += *body.Dy * p.ratio
		}
		p.xPos = clampUnit(p.xPos)
		p.yPos = clampUnit(p.yPos)
	}
	p.mu.Unlock()

	select {
	case p.moveCh <- struct{}{}:
	default:
	}
	return nil
}

func clampUnit(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func (p *PresenterPlugin) worker() {
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-p.moveCh:
		}

		if p.useNative {
			timer := time.NewTimer(presenterMoveInterval)
			select {
			case <-p.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			for {
				select {
				case <-p.moveCh:
				default:
					goto move
				}
			}
		}

	move:
		select {
		case <-p.ctx.Done():
			return
		default:
		}
		p.mu.Lock()
		bounds := p.bounds
		x, y := bounds.point(p.xPos, p.yPos)
		p.mu.Unlock()
		p.moveCursor(x, y)
	}
}

func getScreenBounds(ctx context.Context, exec *sysexec.Exec, goos string) (screenBounds, error) {
	ctx, cancel := context.WithTimeout(ctx, presenterCommandTimeout)
	defer cancel()
	if goos == "darwin" {
		out, err := exec.Output(ctx, "osascript", "-e", "tell application \"Finder\" to get bounds of window of desktop")
		if err != nil {
			return screenBounds{}, fmt.Errorf("presenter: read Finder desktop bounds: %w", err)
		}
		return parseFinderBounds(string(out))
	}

	out, err := exec.Output(ctx, "xdpyinfo")
	if err == nil {
		if bounds, parseErr := parseXDPYInfo(string(out)); parseErr == nil {
			return bounds, nil
		}
	}
	out, err = exec.Output(ctx, "wlr-randr")
	if err == nil {
		if bounds, parseErr := parseWLRRandr(string(out)); parseErr == nil {
			return bounds, nil
		}
	}
	return screenBounds{}, fmt.Errorf("presenter: no supported display-size command succeeded")
}

func parseFinderBounds(output string) (screenBounds, error) {
	var bounds screenBounds
	if _, err := fmt.Sscanf(strings.TrimSpace(output), "%d, %d, %d, %d", &bounds.left, &bounds.top, &bounds.right, &bounds.bottom); err != nil {
		return screenBounds{}, fmt.Errorf("presenter: parse Finder desktop bounds %q: %w", strings.TrimSpace(output), err)
	}
	if err := validateBounds(bounds); err != nil {
		return screenBounds{}, err
	}
	return bounds, nil
}

func parseXDPYInfo(output string) (screenBounds, error) {
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, "dimensions:") {
			continue
		}
		var width, height int
		if _, err := fmt.Sscanf(strings.TrimSpace(line), "dimensions: %dx%d pixels", &width, &height); err == nil {
			bounds := screenBounds{right: width, bottom: height}
			if err := validateBounds(bounds); err == nil {
				return bounds, nil
			}
		}
	}
	return screenBounds{}, fmt.Errorf("presenter: parse xdpyinfo dimensions")
}

func parseWLRRandr(output string) (screenBounds, error) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "x") || !strings.Contains(line, " px") {
			continue
		}
		var width, height int
		if _, err := fmt.Sscanf(line, "%dx%d px", &width, &height); err == nil {
			bounds := screenBounds{right: width, bottom: height}
			if err := validateBounds(bounds); err == nil {
				return bounds, nil
			}
		}
	}
	return screenBounds{}, fmt.Errorf("presenter: parse wlr-randr dimensions")
}

func validateBounds(bounds screenBounds) error {
	if bounds.width() <= 0 || bounds.height() <= 0 || bounds.width() > maxScreenDimension || bounds.height() > maxScreenDimension {
		return fmt.Errorf("presenter: invalid screen bounds %d,%d,%d,%d", bounds.left, bounds.top, bounds.right, bounds.bottom)
	}
	return nil
}

// logMoveError reports the first native cursor move failure.
func (p *PresenterPlugin) logMoveError(err error) {
	if err != nil {
		p.failLog.Do(func() {
			p.logger.Warn("presenter: native cursor move failed", log.Error(err))
		})
	}
}

func (p *PresenterPlugin) moveCursor(x, y int) {
	if p.useNative {
		p.logMoveError(macinput.MoveAbsolute(x, y, false))
		return
	}
	ctx, cancel := context.WithTimeout(p.ctx, presenterCommandTimeout)
	defer cancel()
	name := "ydotool"
	args := []string{"mousemove", "--absolute", "-x", strconv.Itoa(x), "-y", strconv.Itoa(y)}
	if _, err := p.exec.Run(ctx, name, args...); err == nil {
		return
	}
	name = "xdotool"
	args = []string{"mousemove", strconv.Itoa(x), strconv.Itoa(y)}
	if _, err := p.exec.Run(ctx, name, args...); err != nil && p.ctx.Err() == nil {
		p.failLog.Do(func() {
			p.logger.Warn("presenter: move cursor failed", log.String("cmd", name), log.Error(err))
		})
	}
}

// Close stops the presenter worker.
func (p *PresenterPlugin) Close() error {
	p.cancel()
	return nil
}
