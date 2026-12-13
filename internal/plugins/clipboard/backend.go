package clipboard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

// probeBackend picks the clipboard backend, preferring the Wayland socket:
// DISPLAY alone would silently copy to the X clipboard apps never see.
func probeBackend() (clipboardBackend, string) {
	return probeBackendFor(runtime.GOOS)
}

func probeBackendFor(goos string) (clipboardBackend, string) {
	if goos == "darwin" {
		if _, err := exec.LookPath("pbcopy"); err == nil {
			if _, err := exec.LookPath("pbpaste"); err == nil {
				return backendDarwin, ""
			}
		}
		return backendUnknown, ""
	}
	rtDir := os.Getenv("XDG_RUNTIME_DIR")

	// Wayland needs both tools (reads via wl-paste, writes via wl-copy)
	// and a real socket: trust WAYLAND_DISPLAY only if its socket exists,
	// otherwise scan the runtime dir for any live wayland-* socket. A
	// stale env pointing at another session's display would copy there.
	waylandTools := func() bool {
		if _, err := exec.LookPath("wl-paste"); err != nil {
			return false
		}
		_, err := exec.LookPath("wl-copy")
		return err == nil
	}
	if disp := os.Getenv("WAYLAND_DISPLAY"); disp != "" && rtDir != "" {
		if info, err := os.Stat(filepath.Join(rtDir, disp)); err == nil && info.Mode()&os.ModeSocket != 0 {
			if waylandTools() {
				return backendWayland, disp
			}
		}
	}
	if rtDir != "" {
		if entries, err := os.ReadDir(rtDir); err == nil {
			for _, e := range entries {
				name := e.Name()
				if e.Type()&os.ModeSocket != 0 && strings.HasPrefix(name, "wayland-") {
					if waylandTools() {
						return backendWayland, name
					}
				}
			}
		}
	}

	if os.Getenv("DISPLAY") != "" {
		if _, err := exec.LookPath("xclip"); err == nil {
			return backendX11, ""
		}
	}
	return backendUnknown, ""
}

// getBackend returns the cached backend, re-probing while unknown: an early
// failed probe must not stick for the process lifetime. Only known caches.
func (p *ClipboardPlugin) getBackend() (clipboardBackend, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.backend != backendUnknown {
		return p.backend, p.wlDisplay
	}
	backend, disp := p.probe()
	if backend != backendUnknown {
		p.backend = backend
		p.wlDisplay = disp
		p.logger.Debug("clipboard: backend detected",
			log.Int("backend", int(backend)), log.String("wl_display", disp))
	} else if !p.warnedUnknown {
		// Copies are dropped while unknown; say so at Warn once instead of
		// silently losing phone clipboard changes at Debug level.
		p.warnedUnknown = true
		p.logger.Warn("clipboard: no clipboard backend found (need wl-copy+wl-paste, xclip, or pbcopy/pbpaste); clipboard sync unavailable")
	}
	return backend, disp
}

// invalidateBackend drops the cached backend after a tool failure (other
// than empty-selection), so the next operation re-probes instead of
// retrying a broken tool forever.
func (p *ClipboardPlugin) invalidateBackend() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.backend = backendUnknown
	p.wlDisplay = ""
}

// clipboardCmd builds the tool command with WAYLAND_DISPLAY injected; it
// carries no deadline itself — runClipboard applies the timeout around it.
func (p *ClipboardPlugin) clipboardCmd(name string, args ...string) *exec.Cmd {
	// A background context: the deadline lives in runClipboard, which binds
	// a bounded context around execution so a hung tool is killed there.
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.WaitDelay = time.Second
	if _, disp := p.getBackend(); disp != "" {
		cmd.Env = append(os.Environ(), "WAYLAND_DISPLAY="+disp)
	}
	if backend, _ := p.getBackend(); backend == backendDarwin {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = append(cmd.Env, "LC_CTYPE=UTF-8")
	}
	return cmd
}

// runClipboard runs a clipboard subprocess bounded by timeout, wrapping the
// tool's stderr into failures so the real reason surfaces, not "exit status N".
func (p *ClipboardPlugin) runClipboard(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	return p.runClipboardTool(ctx, cmd, clipboardTimeout, true)
}

// runClipboardTool is runClipboard with a caller timeout and optional
// backend invalidation. Image probes pass invalidate=false: a failed image
// tool must not tear down the text backend.
func (p *ClipboardPlugin) runClipboardTool(ctx context.Context, cmd *exec.Cmd, timeout time.Duration, invalidate bool) ([]byte, error) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	timed := exec.CommandContext(tctx, cmd.Path, cmd.Args[1:]...)
	timed.Env = cmd.Env
	timed.WaitDelay = capKillDelay(cmd.WaitDelay)
	timed.Stdin = nil

	var stderr bytes.Buffer
	timed.Stderr = &cappedWriter{w: &stderr, remaining: 4096}

	out, err := timed.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
		if invalidate && !isNoSelection(err) {
			p.invalidateBackend()
		}
	}
	return out, err
}

// runCopy writes via wl-copy/xclip -i with fds on the null device: wl-copy
// forks a persistent manager, so pipes would never EOF and Wait would hang.
func (p *ClipboardPlugin) runCopy(ctx context.Context, cmd *exec.Cmd, stdin io.Reader) error {
	tctx, cancel := context.WithTimeout(ctx, clipboardTimeout)
	defer cancel()

	timed := exec.CommandContext(tctx, cmd.Path, cmd.Args[1:]...)
	timed.Env = cmd.Env
	timed.WaitDelay = capKillDelay(cmd.WaitDelay)
	timed.Stdin = stdin
	timed.Stdout = nil
	timed.Stderr = nil
	if err := timed.Run(); err != nil {
		if !isNoSelection(err) {
			p.invalidateBackend()
		}
		return err
	}
	return nil
}

// capKillDelay bounds how long Wait may block after killing the child: a
// bare exec defaults to no bound, and a forked grandchild would pin it open.
func capKillDelay(d time.Duration) time.Duration {
	if d <= 0 {
		return time.Second
	}
	return d
}

// isNoSelection reports whether a tool failure means empty clipboard rather
// than a broken tool: it matches the tools' "nothing here" messages.
func isNoSelection(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "no selection") ||
		strings.Contains(s, "nothing is copied") ||
		strings.Contains(s, "no data")
}
