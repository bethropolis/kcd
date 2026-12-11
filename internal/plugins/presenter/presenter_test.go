package presenter

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/sysexec"
)

type presenterCall struct {
	name string
	args []string
}

type presenterRunner struct {
	mu      sync.Mutex
	outputs map[string]string
	calls   chan presenterCall
	started chan struct{}
	resume  chan struct{}
}

func (r *presenterRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	call := presenterCall{name: name, args: append([]string(nil), args...)}
	if r.calls != nil {
		r.calls <- call
	}
	if r.started != nil {
		r.started <- struct{}{}
		<-r.resume
	}
	return nil, nil
}

func (r *presenterRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "osascript" && !reflect.DeepEqual(args, []string{"-e", `tell application "Finder" to get bounds of window of desktop`}) {
		return nil, errors.New("unexpected osascript arguments")
	}
	if output, ok := r.outputs[name]; ok {
		return []byte(output), nil
	}
	return nil, errors.New("command unavailable")
}

func (*presenterRunner) RunInput(context.Context, string, string, ...string) ([]byte, error) {
	return nil, errors.New("unused")
}

func (*presenterRunner) LookPath(string) (string, error) { return "", errors.New("unused") }

func TestParseFinderBounds(t *testing.T) {
	tests := []struct {
		name string
		text string
		want screenBounds
	}{
		{"retina and external desktop points", "0, 0, 3390, 1080", screenBounds{right: 3390, bottom: 1080}},
		{"negative display origin", "-1440, 0, 1920, 1080", screenBounds{left: -1440, right: 1920, bottom: 1080}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseFinderBounds(tc.text)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("bounds = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestParseFinderBoundsRejectsInvalidValues(t *testing.T) {
	for _, input := range []string{"bad", "0, 0, 0, 1080", "0, 0, 99999999, 1080"} {
		if _, err := parseFinderBounds(input); err == nil {
			t.Errorf("parseFinderBounds(%q) succeeded", input)
		}
	}
}

func TestScreenBoundsPointIncludesDisplayOrigin(t *testing.T) {
	bounds := screenBounds{left: -1440, top: -200, right: 1920, bottom: 1080}
	x, y := bounds.point(0.5, 0.5)
	if x != 239 || y != 439 {
		t.Fatalf("center = (%d, %d), want (239, 439)", x, y)
	}
	x, y = bounds.point(1, 1)
	if x != 1919 || y != 1079 {
		t.Fatalf("bottom-right = (%d, %d), want (1919, 1079)", x, y)
	}
}

func TestParseLinuxScreenSizes(t *testing.T) {
	x11, err := parseXDPYInfo("screen #0:\n  dimensions: 2560x1440 pixels (677x381 millimeters)\n")
	if err != nil || x11.width() != 2560 || x11.height() != 1440 {
		t.Fatalf("X11 bounds = %#v, err %v", x11, err)
	}
	wayland, err := parseWLRRandr("eDP-1 \"Built-in display\"\n  1920x1080 px, 60.000000 Hz (current)\n")
	if err != nil || wayland.width() != 1920 || wayland.height() != 1080 {
		t.Fatalf("Wayland bounds = %#v, err %v", wayland, err)
	}
}

func TestGetScreenBoundsDarwinUsesFinderBounds(t *testing.T) {
	runner := &presenterRunner{outputs: map[string]string{"osascript": "0, 0, 3390, 1080\n"}}
	bounds, err := getScreenBounds(context.Background(), sysexec.New(runner), "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if bounds.width() != 3390 || bounds.height() != 1080 {
		t.Fatalf("bounds = %#v", bounds)
	}
}

func TestPresenterDeltasAccumulateClampAndStopResets(t *testing.T) {
	p := presenterForTest()
	p.ratio = 1

	dx1, dy1 := 0.1, 0.2
	body1, _ := json.Marshal(PresenterBody{Dx: &dx1, Dy: &dy1})
	if err := p.Handle(context.Background(), nil, &protocol.Packet{Body: body1}); err != nil {
		t.Fatalf("Handle 1: %v", err)
	}
	dx2, dy2 := 0.05, -0.1
	body2, _ := json.Marshal(PresenterBody{Dx: &dx2, Dy: &dy2})
	if err := p.Handle(context.Background(), nil, &protocol.Packet{Body: body2}); err != nil {
		t.Fatalf("Handle 2: %v", err)
	}
	if p.xPos < 0.64 || p.xPos > 0.66 || p.yPos < 0.59 || p.yPos > 0.61 {
		t.Fatalf("positions = (%f, %f), want about (0.65, 0.60)", p.xPos, p.yPos)
	}

	large := 100.0
	body3, _ := json.Marshal(PresenterBody{Dx: &large, Dy: &large})
	if err := p.Handle(context.Background(), nil, &protocol.Packet{Body: body3}); err != nil {
		t.Fatalf("Handle clamp: %v", err)
	}
	if p.xPos != 1 || p.yPos != 1 {
		t.Fatalf("clamped positions = (%f, %f)", p.xPos, p.yPos)
	}

	stop := true
	stopBody, _ := json.Marshal(PresenterBody{Stop: &stop})
	if err := p.Handle(context.Background(), nil, &protocol.Packet{Body: stopBody}); err != nil {
		t.Fatalf("Handle stop: %v", err)
	}
	if p.xPos != 0.5 || p.yPos != 0.5 {
		t.Fatalf("reset positions = (%f, %f)", p.xPos, p.yPos)
	}
}

func TestPresenterRejectsMalformedAndNonFiniteInput(t *testing.T) {
	p := presenterForTest()
	for _, body := range []string{"{", `{"dx":1e999}`, `{"dy":-1e999}`} {
		if err := p.Handle(context.Background(), nil, &protocol.Packet{Body: []byte(body)}); err == nil {
			t.Errorf("Handle(%s) succeeded", body)
		}
	}
}

func TestPresenterCoalescesDarwinMoves(t *testing.T) {
	runner := &presenterRunner{
		calls:   make(chan presenterCall, 4),
		started: make(chan struct{}, 4),
		resume:  make(chan struct{}, 4),
	}
	p := presenterForTest()
	p.exec = sysexec.New(runner)
	p.goos = "darwin"
	go p.worker()
	t.Cleanup(func() { _ = p.Close() })

	if err := p.Handle(context.Background(), nil, presenterPacket(0.1)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runner.started:
	case <-time.After(time.Second):
		t.Fatal("first coalesced move did not reach runner")
	}
	for range 5 {
		if err := p.Handle(context.Background(), nil, presenterPacket(0.01)); err != nil {
			t.Fatal(err)
		}
	}
	runner.resume <- struct{}{}
	select {
	case <-runner.started:
	case <-time.After(time.Second):
		t.Fatal("latest coalesced move did not reach runner")
	}
	runner.resume <- struct{}{}
	select {
	case <-runner.calls:
	case <-time.After(time.Second):
		t.Fatal("first cursor command was not recorded")
	}
	select {
	case <-runner.calls:
	case <-time.After(time.Second):
		t.Fatal("coalesced cursor command was not recorded")
	}
	select {
	case call := <-runner.calls:
		t.Fatalf("unexpected extra cursor command: %#v", call)
	case <-time.After(presenterMoveInterval + 20*time.Millisecond):
	}
}

func presenterForTest() *PresenterPlugin {
	return &PresenterPlugin{
		logger: log.Nop(),
		xPos:   0.5,
		yPos:   0.5,
		ratio:  1,
		bounds: screenBounds{right: 1920, bottom: 1080},
		moveCh: make(chan struct{}, 1),
		ctx:    context.Background(),
		cancel: func() {},
	}
}

func TestPresenterUseNativeBackendSelection(t *testing.T) {
	cases := []struct {
		goos    string
		backend string
		want    bool
	}{
		{"darwin", "auto", true},
		{"darwin", "native", true},
		{"darwin", "cliclick", true},
		{"darwin", "ydotool", false},
		{"linux", "auto", false},
		{"linux", "native", false},
		{"linux", "cliclick", false},
	}
	for _, tc := range cases {
		if got := presenterUseNative(tc.goos, tc.backend); got != tc.want {
			t.Errorf("presenterUseNative(%q, %q) = %v, want %v", tc.goos, tc.backend, got, tc.want)
		}
	}
}

func presenterPacket(dx float64) *protocol.Packet {
	body, _ := json.Marshal(PresenterBody{Dx: &dx})
	return &protocol.Packet{Body: body}
}
