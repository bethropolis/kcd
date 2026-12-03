package mousepad

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/sysexec"
)

type cliclickTestRunner struct{ calls chan []string }

func (r *cliclickTestRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls <- append([]string{name}, args...)
	return nil, nil
}
func (*cliclickTestRunner) Output(context.Context, string, ...string) ([]byte, error) {
	return nil, nil
}
func (*cliclickTestRunner) RunInput(context.Context, string, string, ...string) ([]byte, error) {
	return nil, nil
}
func (*cliclickTestRunner) LookPath(string) (string, error) { return "", errors.New("unused") }

func TestCliclickMousepadCommands(t *testing.T) {
	got := []string{
		cliclickDelta(5), cliclickDelta(-3), cliclickSpecialKey(4),
		cliclickSpecialKey(13), cliclickSpecialKey(32), cliclickSpecialKey(15),
	}
	want := []string{"+5", "-3", "arrow-left", "fwd-delete", "f12", ""}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("mapping %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCliclickModifiers(t *testing.T) {
	got := cliclickModifiers(MousepadBody{Ctrl: true, Alt: true, Shift: true, Super: true})
	want := []string{"ctrl", "alt", "shift", "cmd"}
	if len(got) != len(want) {
		t.Fatalf("modifiers = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("modifier %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestValidCliclickDelta(t *testing.T) {
	for _, value := range []float64{-1_000_000, 0, 1_000_000} {
		if !validCliclickDelta(value) {
			t.Errorf("validCliclickDelta(%v) = false", value)
		}
	}
	for _, value := range []float64{-1_000_001, 1_000_001} {
		if validCliclickDelta(value) {
			t.Errorf("validCliclickDelta(%v) = true", value)
		}
	}
}

func TestCliclickMovementIsCoalesced(t *testing.T) {
	p := &MousepadPlugin{useCliclick: true}
	if got := p.moveInterval(); got < 30*time.Millisecond {
		t.Fatalf("move interval = %s, want process-batching interval", got)
	}
}

func TestCliclickPassesActionsAsSeparateArguments(t *testing.T) {
	runner := &cliclickTestRunner{calls: make(chan []string, 4)}
	p := &MousepadPlugin{ctx: context.Background(), exec: sysexec.New(runner), logger: log.Nop()}
	p.handleCliclickEvent(MousepadBody{Key: "hello; world", Ctrl: true, Super: true})
	assertCliclickCall(t, runner.calls, []string{"cliclick", "kd:ctrl,cmd", "t:hello; world", "ku:cmd,ctrl"})

	p.handleCliclickEvent(MousepadBody{SpecialKey: 4, Shift: true})
	assertCliclickCall(t, runner.calls, []string{"cliclick", "kd:shift", "kp:arrow-left", "ku:shift"})
}

func TestCliclickDragLifecycle(t *testing.T) {
	runner := &cliclickTestRunner{calls: make(chan []string, 4)}
	p := &MousepadPlugin{ctx: context.Background(), exec: sysexec.New(runner), logger: log.Nop()}
	p.handleCliclickEvent(MousepadBody{SingleHold: true})
	assertCliclickCall(t, runner.calls, []string{"cliclick", "dd:."})
	p.handleCliclickMove(MousepadBody{Dx: 5, Dy: -2})
	assertCliclickCall(t, runner.calls, []string{"cliclick", "dm:+5,-2"})
	p.handleCliclickEvent(MousepadBody{SingleRel: true})
	assertCliclickCall(t, runner.calls, []string{"cliclick", "du:."})
	if p.cliclickLeftHeld {
		t.Fatal("left button remains held after release")
	}
}

func assertCliclickCall(t *testing.T, calls <-chan []string, want []string) {
	t.Helper()
	select {
	case got := <-calls:
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("cliclick argv = %#v, want %#v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cliclick command")
	}
}
