package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/doctor"
	"github.com/bethropolis/kcd/internal/termcolor"
)

var ansiPattern = regexp.MustCompile("\x1b\\[[0-9;]*m")

func doctorTestChecks() []doctor.Check {
	return []doctor.Check{
		{Name: "config file readable", Pass: true},
		{Name: "cert file exists", Optional: true, Detail: "will be generated"},
		{Name: "daemon running", Detail: "daemon not reachable"},
	}
}

// enabledDoctorPalette forces color on via ModeAlways so the test does not
// depend on the test runner's stdout being a terminal.
func enabledDoctorPalette(t *testing.T) termcolor.Palette {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	t.Cleanup(func() { _ = w.Close() })

	prev := termcolor.ModeNow()
	termcolor.SetMode(termcolor.ModeAlways)
	t.Cleanup(func() { termcolor.SetMode(prev) })

	palette := termcolor.For(w)
	if !palette.Enabled() {
		t.Fatal("ModeAlways palette is disabled, want enabled")
	}
	return palette
}

func TestDoctorRenderColorOffExactOutput(t *testing.T) {
	cases := []struct {
		name       string
		checks     []doctor.Check
		want       string
		wantFailed bool
	}{
		{
			name:       "mixed results",
			checks:     doctorTestChecks(),
			want:       "✓ config file readable\n• cert file exists (optional) — will be generated\n✗ daemon running — daemon not reachable\n\nSome checks failed.\n",
			wantFailed: true,
		},
		{
			name:       "all passed",
			checks:     []doctor.Check{{Name: "config file readable", Pass: true}},
			want:       "✓ config file readable\n\nAll checks passed.\n",
			wantFailed: false,
		},
		{
			name:   "no checks",
			checks: nil,
			want:   "\nAll checks passed.\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			failed := renderDoctorChecks(&b, tc.checks, termcolor.Palette{})
			if b.String() != tc.want {
				t.Errorf("output = %q, want %q", b.String(), tc.want)
			}
			if failed != tc.wantFailed {
				t.Errorf("anyFailed = %t, want %t", failed, tc.wantFailed)
			}
		})
	}
}

func TestDoctorRenderColorOn(t *testing.T) {
	checks := doctorTestChecks()

	var off strings.Builder
	renderDoctorChecks(&off, checks, termcolor.Palette{})

	var on strings.Builder
	failed := renderDoctorChecks(&on, checks, enabledDoctorPalette(t))
	if !failed {
		t.Error("anyFailed = false, want true")
	}

	want := "\x1b[32m✓\x1b[0m config file readable\n" +
		"\x1b[31m•\x1b[0m cert file exists (optional) — will be generated\n" +
		"\x1b[31m✗\x1b[0m daemon running — daemon not reachable\n" +
		"\nSome checks failed.\n"
	if on.String() != want {
		t.Errorf("colored output = %q, want %q", on.String(), want)
	}
	if stripped := ansiPattern.ReplaceAllString(on.String(), ""); stripped != off.String() {
		t.Errorf("stripped colored output = %q, want plain output %q", stripped, off.String())
	}
}

func TestDoctorRenderPipeNoColor(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer func() { _ = r.Close() }()
	defer func() { _ = w.Close() }()

	prev := termcolor.ModeNow()
	termcolor.SetMode(termcolor.ModeAuto)
	t.Cleanup(func() { termcolor.SetMode(prev) })
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "")
	t.Setenv("CLICOLOR", "")

	palette := termcolor.For(w)
	if palette.Enabled() {
		t.Fatal("palette for a pipe is enabled, want disabled")
	}

	var b strings.Builder
	renderDoctorChecks(&b, doctorTestChecks(), palette)
	if strings.Contains(b.String(), "\x1b[") {
		t.Errorf("pipe output contains escapes: %q", b.String())
	}

	var off strings.Builder
	renderDoctorChecks(&off, doctorTestChecks(), termcolor.Palette{})
	if b.String() != off.String() {
		t.Errorf("pipe output = %q, want plain output %q", b.String(), off.String())
	}
}
