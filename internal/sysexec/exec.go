// Package sysexec runs desktop tools behind an injectable process boundary.
package sysexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

// Runner is the process boundary used by Exec and replaceable in tests.
type Runner interface {
	Run(context.Context, string, ...string) ([]byte, error)
	RunInput(context.Context, string, string, ...string) ([]byte, error)
	Output(context.Context, string, ...string) ([]byte, error)
	LookPath(string) (string, error)
}

// StreamRunner is an optional interface for runners that support streaming commands.
type StreamRunner interface {
	StartStream(context.Context, string, ...string) (io.WriteCloser, error)
}

// OSRunner executes commands using the host process APIs.
type OSRunner struct{}

func (OSRunner) StartStream(ctx context.Context, name string, args ...string) (io.WriteCloser, error) {
	cmd := newCommand(ctx, name, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		<-ctx.Done()
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()
	return stdin, nil
}

func (OSRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return newCommand(ctx, name, args...).CombinedOutput()
}

func (OSRunner) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return newCommand(ctx, name, args...).Output()
}

func (OSRunner) RunInput(ctx context.Context, input, name string, args ...string) ([]byte, error) {
	cmd := newCommand(ctx, name, args...)
	cmd.Stdin = strings.NewReader(input)
	return cmd.CombinedOutput()
}

func (OSRunner) RunInputEnv(ctx context.Context, input, name string, env []string, args ...string) ([]byte, error) {
	cmd := newCommand(ctx, name, args...)
	cmd.Stdin = strings.NewReader(input)
	cmd.Env = append(os.Environ(), env...)
	return cmd.CombinedOutput()
}

func (OSRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

// Exec runs commands through a Runner and caches successful executable lookups.
type Exec struct {
	runner Runner
	mu     sync.Mutex
	paths  map[string]string
}

const (
	// asyncTimeout allows desktop services to start while bounding best-effort commands.
	asyncTimeout = 10 * time.Second
	// commandWaitDelay bounds time waiting for descendants that inherit output pipes.
	commandWaitDelay = time.Second
)

func newCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = commandWaitDelay
	return cmd
}

// New creates an execution facade backed by runner.
func New(runner Runner) *Exec {
	if runner == nil {
		runner = OSRunner{}
	}
	return &Exec{runner: runner, paths: make(map[string]string)}
}

// maxErrorOutputTail bounds diagnostics wrapped into Run errors.
const maxErrorOutputTail = 500

func (e *Exec) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := e.runner.Run(ctx, name, args...)
	if err != nil {
		if tail := strings.TrimSpace(string(out)); tail != "" {
			if len(tail) > maxErrorOutputTail {
				tail = tail[len(tail)-maxErrorOutputTail:]
			}
			return out, fmt.Errorf("%w: %s", err, tail)
		}
	}
	return out, err
}

func (e *Exec) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return e.runner.Output(ctx, name, args...)
}

func (e *Exec) RunInput(ctx context.Context, input, name string, args ...string) ([]byte, error) {
	return e.runner.RunInput(ctx, input, name, args...)
}

// StartStream begins a streaming command using the configured runner if supported.
func (e *Exec) StartStream(ctx context.Context, name string, args ...string) (io.WriteCloser, error) {
	if sr, ok := e.runner.(StreamRunner); ok {
		return sr.StartStream(ctx, name, args...)
	}
	return nil, errors.New("streaming not supported by runner")
}

// RunInputEnv runs a command with additional environment entries when the
// configured runner supports environment-aware execution.
func (e *Exec) RunInputEnv(ctx context.Context, input, name string, env []string, args ...string) ([]byte, error) {
	if runner, ok := e.runner.(interface {
		RunInputEnv(context.Context, string, string, []string, ...string) ([]byte, error)
	}); ok {
		return runner.RunInputEnv(ctx, input, name, env, args...)
	}
	if len(env) > 0 {
		// Silently dropping requested env (hook KCD_* vars, LC_CTYPE)
		// makes failures undiagnosable; refuse instead.
		return nil, fmt.Errorf("sysexec: runner does not support custom environment")
	}
	return e.runner.RunInput(ctx, input, name, args...)
}

func (e *Exec) LookPath(name string) (string, error) {
	e.mu.Lock()
	if path, ok := e.paths[name]; ok {
		e.mu.Unlock()
		return path, nil
	}
	e.mu.Unlock()
	path, err := e.runner.LookPath(name)
	if err == nil {
		e.mu.Lock()
		e.paths[name] = path
		e.mu.Unlock()
	}
	return path, err
}

// RunAsync executes a command in a goroutine with a bounded lifetime.
func (e *Exec) RunAsync(logger log.Logger, name string, args ...string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), asyncTimeout)
		defer cancel()
		if _, err := e.Run(ctx, name, args...); err != nil {
			logger.Warn("subprocess failed", log.String("cmd", name), log.Error(err))
		}
	}()
}

// StartDetached starts name fire-and-forget for GUI openers (file managers,
// browsers). On Linux with a systemd user manager it runs the command in a
// transient scope, so a heavyweight GUI does not consume the daemon
// service's TasksMax/MemoryMax budget or die with the service cgroup.
// Everywhere else (macOS, containers, no systemd) it spawns directly. A
// reaper goroutine waits so short-lived launchers (xdg-open) do not linger
// as zombies counting against the pids controller.
func (e *Exec) StartDetached(ctx context.Context, name string, args ...string) error {
	argv := detachedArgv(runtime.GOOS, e.LookPath, name, args...)
	if err := e.startDetachedArgv(ctx, argv); err == nil {
		return nil
	} else if argv[0] == "systemd-run" {
		// No reachable user manager (container, headless): plain spawn.
		return e.startDetachedArgv(ctx, append([]string{name}, args...))
	} else {
		return err
	}
}

func (e *Exec) startDetachedArgv(ctx context.Context, argv []string) error {
	cmd := newCommand(ctx, argv[0], argv[1:]...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func detachedArgv(goos string, lookPath func(string) (string, error), name string, args ...string) []string {
	if goos == "linux" {
		if _, err := lookPath("systemd-run"); err == nil {
			argv := []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "--", name}
			return append(argv, args...)
		}
	}
	return append([]string{name}, args...)
}

// StartDetached starts name detached via the default OS-backed Exec. See
// (*Exec).StartDetached.
func StartDetached(ctx context.Context, name string, args ...string) error {
	return defaultExec.StartDetached(ctx, name, args...)
}

var defaultExec = New(OSRunner{})

func Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return defaultExec.Run(ctx, name, args...)
}
func Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return defaultExec.Output(ctx, name, args...)
}
func LookPath(name string) (string, error) { return defaultExec.LookPath(name) }
func RunAsync(logger log.Logger, name string, args ...string) {
	defaultExec.RunAsync(logger, name, args...)
}
