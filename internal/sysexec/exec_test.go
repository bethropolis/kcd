package sysexec

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

type fakeRunner struct {
	runCalls  int
	outCalls  int
	pathCalls int
	asyncDone chan struct{}
}

func (f *fakeRunner) Run(context.Context, string, ...string) ([]byte, error) {
	f.runCalls++
	if f.asyncDone != nil {
		close(f.asyncDone)
	}
	return []byte("combined"), errors.New("failed")
}
func (f *fakeRunner) Output(context.Context, string, ...string) ([]byte, error) {
	f.outCalls++
	return []byte("stdout"), nil
}
func (f *fakeRunner) RunInput(ctx context.Context, input, name string, args ...string) ([]byte, error) {
	return f.Run(ctx, name, args...)
}
func (f *fakeRunner) LookPath(name string) (string, error) {
	f.pathCalls++
	return "/bin/" + name, nil
}

func TestExecDelegatesRunAndOutput(t *testing.T) {
	runner := &fakeRunner{}
	e := New(runner)
	out, err := e.Run(context.Background(), "cmd")
	if err == nil || string(out) != "combined" {
		t.Fatalf("Run = %q, %v", out, err)
	}
	out, err = e.Output(context.Background(), "cmd")
	if err != nil || string(out) != "stdout" {
		t.Fatalf("Output = %q, %v", out, err)
	}
}

func TestLookPathCachesSuccessfulResult(t *testing.T) {
	runner := &fakeRunner{}
	e := New(runner)
	for range 2 {
		path, err := e.LookPath("tool")
		if err != nil || path != "/bin/tool" {
			t.Fatalf("LookPath = %q, %v", path, err)
		}
	}
	if runner.pathCalls != 1 {
		t.Fatalf("LookPath calls = %d, want 1", runner.pathCalls)
	}
}

func TestDetachedArgv(t *testing.T) {
	found := func(string) (string, error) { return "/usr/bin/systemd-run", nil }
	missing := func(string) (string, error) { return "", errors.New("not found") }
	scope := []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "--", "xdg-open", "/mnt/phone"}
	plain := []string{"xdg-open", "/mnt/phone"}

	cases := []struct {
		name     string
		goos     string
		lookPath func(string) (string, error)
		want     []string
	}{
		{"linux with systemd-run", "linux", found, scope},
		{"linux without systemd-run", "linux", missing, plain},
		{"darwin always plain", "darwin", found, plain},
		{"other OS plain", "windows", found, plain},
	}
	for _, tc := range cases {
		got := detachedArgv(tc.goos, tc.lookPath, "xdg-open", "/mnt/phone")
		if len(got) != len(tc.want) {
			t.Fatalf("%s: argv = %q, want %q", tc.name, got, tc.want)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: argv = %q, want %q", tc.name, got, tc.want)
			}
		}
	}
}

func TestStartDetachedSpawnsAndReportsMissing(t *testing.T) {
	trueBin := ""
	for _, candidate := range []string{"/bin/true", "/usr/bin/true"} {
		if _, err := os.Stat(candidate); err == nil {
			trueBin = candidate
			break
		}
	}
	if trueBin == "" {
		t.Skip("no true binary available")
	}
	if err := New(nil).StartDetached(context.Background(), trueBin); err != nil {
		t.Fatalf("StartDetached(true) = %v, want nil (systemd scope or plain fallback)", err)
	}
	plain := New(noSystemdRunRunner{})
	if err := plain.StartDetached(context.Background(), trueBin); err != nil {
		t.Fatalf("StartDetached(true, no systemd) = %v, want nil", err)
	}
	if err := plain.StartDetached(context.Background(), "/nonexistent/kcd-definitely-missing-binary"); err == nil {
		t.Fatal("StartDetached(missing) = nil, want error")
	}
}

type noSystemdRunRunner struct{}

func (noSystemdRunRunner) Run(context.Context, string, ...string) ([]byte, error) { return nil, nil }
func (noSystemdRunRunner) Output(context.Context, string, ...string) ([]byte, error) {
	return nil, nil
}
func (noSystemdRunRunner) RunInput(context.Context, string, string, ...string) ([]byte, error) {
	return nil, nil
}
func (noSystemdRunRunner) LookPath(string) (string, error) { return "", errors.New("not found") }

func TestRunAsyncReturnsAndRuns(t *testing.T) {
	runner := &fakeRunner{asyncDone: make(chan struct{})}
	start := time.Now()
	New(runner).RunAsync(log.Nop(), "tool")
	if time.Since(start) > time.Second {
		t.Fatal("RunAsync blocked")
	}
	select {
	case <-runner.asyncDone:
	case <-time.After(time.Second):
		t.Fatal("async command did not run")
	}
}
