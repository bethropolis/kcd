package audio

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/sysexec"
)

type audioRunner struct {
	calls        [][]string
	volumeOutput string
}

func (r *audioRunner) LookPath(name string) (string, error) {
	if name == "wpctl" {
		return "/usr/bin/wpctl", nil
	}
	return "", errors.New("missing")
}
func (r *audioRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	if name == "wpctl" && len(args) > 0 && args[0] == "get-volume" {
		if r.volumeOutput != "" {
			return []byte(r.volumeOutput), nil
		}
		return []byte("Volume: 0.42 [MUTED]"), nil
	}
	return nil, errors.New("unexpected output call")
}
func (r *audioRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return nil, nil
}
func (r *audioRunner) RunInput(context.Context, string, string, ...string) ([]byte, error) {
	return nil, errors.New("unexpected input call")
}

func TestBackendReadAndSet(t *testing.T) {
	runner := &audioRunner{}
	backend := NewForOS("linux", sysexec.New(runner))
	volume, muted, err := backend.Read(context.Background())
	if err != nil || volume != 42 || !muted {
		t.Fatalf("Read = %d, %t, %v", volume, muted, err)
	}
	if err := backend.Set(context.Background(), 0, false); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 2 || !strings.Contains(strings.Join(runner.calls[0], " "), "set-volume @DEFAULT_AUDIO_SINK@ 0%") || !strings.Contains(strings.Join(runner.calls[1], " "), "set-mute @DEFAULT_AUDIO_SINK@ 0") {
		t.Fatalf("commands = %#v", runner.calls)
	}
}

type darwinAudioRunner struct {
	calls        [][]string
	volumeOutput string
	muteOutput   string
}

func (*darwinAudioRunner) LookPath(string) (string, error) { return "", errors.New("not used") }
func (r *darwinAudioRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	if name != "osascript" || len(args) != 2 || args[0] != "-e" {
		return nil, errors.New("unexpected output call")
	}
	switch args[1] {
	case "output volume of (get volume settings)":
		return []byte(r.volumeOutput), nil
	case "output muted of (get volume settings)":
		return []byte(r.muteOutput), nil
	default:
		return nil, errors.New("unexpected AppleScript")
	}
}
func (r *darwinAudioRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return nil, nil
}
func (*darwinAudioRunner) RunInput(context.Context, string, string, ...string) ([]byte, error) {
	return nil, errors.New("unexpected input call")
}

func TestDarwinBackendReadSetAndMissingValue(t *testing.T) {
	runner := &darwinAudioRunner{volumeOutput: "73\n", muteOutput: "true\n"}
	backend := NewForOS("darwin", sysexec.New(runner))
	if backend.Name() != "osascript" {
		t.Fatalf("backend = %q, want osascript", backend.Name())
	}
	volume, muted, err := backend.Read(context.Background())
	if err != nil || volume != 73 || !muted {
		t.Fatalf("Read() = %d, %t, %v", volume, muted, err)
	}
	if err := backend.Set(context.Background(), 50, false); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"osascript", "-e", "set volume output volume 50"},
		{"osascript", "-e", "set volume output muted false"},
	}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Fatalf("commands = %#v, want %#v", runner.calls, want)
	}
	runner.volumeOutput = "missing value\n"
	if _, _, err := backend.Read(context.Background()); err == nil {
		t.Fatal("Read accepted missing value")
	}
}

type fallbackRunner struct{}

func (fallbackRunner) LookPath(name string) (string, error) {
	return "/usr/bin/" + name, nil
}
func (fallbackRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	switch name {
	case "wpctl":
		return nil, errors.New("wpctl daemon gone")
	case "pactl":
		if len(args) > 0 && args[0] == "get-sink-volume" {
			return []byte("Volume: front-left: 32768 / 50% / -19.26 dB"), nil
		}
		return []byte("Mute: no"), nil
	}
	return nil, errors.New("unexpected")
}
func (fallbackRunner) Run(context.Context, string, ...string) ([]byte, error) { return nil, nil }
func (fallbackRunner) RunInput(context.Context, string, string, ...string) ([]byte, error) {
	return nil, nil
}

func TestBackendFallsBackToPactlWhenWpctlFails(t *testing.T) {
	backend := NewForOS("linux", sysexec.New(fallbackRunner{}))
	if backend.Name() != "wpctl" {
		t.Fatalf("initial backend = %q, want wpctl", backend.Name())
	}
	volume, muted, err := backend.Read(context.Background())
	if err != nil || volume != 50 || muted {
		t.Fatalf("Read after fallback = %d, %t, %v; want 50, false", volume, muted, err)
	}
	if backend.Name() != "pactl" {
		t.Fatalf("backend after fallback = %q, want pactl", backend.Name())
	}
}

func TestWPCTLVolumeRoundsRepresentablePercentage(t *testing.T) {
	runner := &audioRunner{volumeOutput: "Volume: 0.29"}
	backend := NewForOS("linux", sysexec.New(runner))
	volume, muted, err := backend.Read(context.Background())
	if err != nil || volume != 29 || muted {
		t.Fatalf("Read = %d, %t, %v; want 29, false", volume, muted, err)
	}
}
