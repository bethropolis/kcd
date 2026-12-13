package termcolor

import (
	"os"
	"strings"
	"testing"
)

func envOf(pairs map[string]string) func(string) string {
	return func(key string) string { return pairs[key] }
}

func TestDetectOrder(t *testing.T) {
	ttyTERM := map[string]string{"TERM": "xterm-256color"}
	cases := []struct {
		name  string
		env   map[string]string
		isTTY bool
		mode  Mode
		want  bool
	}{
		{"never wins over force", map[string]string{"TERM": "xterm", "CLICOLOR_FORCE": "1"}, true, ModeNever, false},
		{"always wins over NO_COLOR and pipe", map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, false, ModeAlways, true},
		{"NO_COLOR beats force", map[string]string{"TERM": "xterm", "NO_COLOR": "1", "CLICOLOR_FORCE": "1"}, true, ModeAuto, false},
		{"NO_COLOR empty does not disable", map[string]string{"TERM": "xterm", "NO_COLOR": ""}, true, ModeAuto, true},
		{"force on a pipe", map[string]string{"TERM": "xterm", "CLICOLOR_FORCE": "1"}, false, ModeAuto, true},
		{"force zero falls through to TTY check", map[string]string{"TERM": "xterm", "CLICOLOR_FORCE": "0"}, false, ModeAuto, false},
		{"force zero on TTY still on", map[string]string{"TERM": "xterm", "CLICOLOR_FORCE": "0"}, true, ModeAuto, true},
		{"CLICOLOR=0 off", map[string]string{"TERM": "xterm", "CLICOLOR": "0"}, true, ModeAuto, false},
		{"TERM dumb off", map[string]string{"TERM": "dumb"}, true, ModeAuto, false},
		{"TERM empty off", map[string]string{}, true, ModeAuto, false},
		{"pipe off", ttyTERM, false, ModeAuto, false},
		{"tty on", ttyTERM, true, ModeAuto, true},
		{"auto is default zero", ttyTERM, true, Mode(0), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Detect(envOf(tc.env), tc.isTTY, tc.mode); got != tc.want {
				t.Fatalf("Detect(%v, tty=%t, mode=%d) = %t, want %t", tc.env, tc.isTTY, tc.mode, got, tc.want)
			}
		})
	}
}

func TestPaintDisabledIsIdentity(t *testing.T) {
	p := Palette{enabled: false}
	if got := p.Paint(StyleGreen, "PAIRED"); got != "PAIRED" {
		t.Fatalf("disabled Paint = %q, want unchanged", got)
	}
}

func TestPaintEnabledWrapsAndResets(t *testing.T) {
	p := Palette{enabled: true}
	if got, want := p.Paint(StyleGreen, "PAIRED"), "\x1b[32mPAIRED\x1b[0m"; got != want {
		t.Fatalf("enabled Paint = %q, want %q", got, want)
	}
	if got := p.Paint(Style(99), "x"); got != "x" {
		t.Fatalf("unknown style Paint = %q, want unchanged", got)
	}
	if got := p.Paint(StyleRed, ""); got != "" {
		t.Fatalf("empty Paint = %q, want empty (no stray escapes)", got)
	}
}

func TestForPipeIsDisabled(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	SetMode(ModeAuto)
	if For(w).Enabled() {
		t.Fatal("pipe must not be treated as a terminal")
	}
	SetMode(ModeAlways)
	if !For(w).Enabled() {
		t.Fatal("--color=always must enable color on a pipe")
	}
	SetMode(ModeAuto)
}

func TestPad(t *testing.T) {
	cases := []struct {
		text  string
		width int
		want  string
	}{
		{"ab", 4, "ab  "},
		{"abcd", 2, "abcd"},
		{"", 2, "  "},
		{"✓", 3, "✓  "},
		{"—x", 4, "—x  "},
		{"\x1b[32mPAIRED\x1b[0m", 8, "\x1b[32mPAIRED\x1b[0m  "},
		{"\x1b[2mab\x1b[0mc", 5, "\x1b[2mab\x1b[0mc  "},
	}
	for _, tc := range cases {
		if got := Pad(tc.text, tc.width); got != tc.want {
			t.Errorf("Pad(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
		}
	}
}

func TestPaintCombinedStyles(t *testing.T) {
	p := Palette{enabled: true}
	if got, want := p.Paint(StyleBold|StyleYellow, "COMMANDS:"), "\x1b[1;33mCOMMANDS:\x1b[0m"; got != want {
		t.Fatalf("bold+yellow = %q, want %q", got, want)
	}
	if got, want := p.Paint(StyleBold|StyleCyan, "kcd"), "\x1b[1;36mkcd\x1b[0m"; got != want {
		t.Fatalf("bold+cyan = %q, want %q", got, want)
	}
	if got := p.Paint(Style(1<<20), "x"); got != "x" {
		t.Fatalf("unknown bits Paint = %q, want unchanged", got)
	}
	if got := Pad(p.Paint(StyleBold|StyleYellow, "AB"), 4); got != "\x1b[1;33mAB\x1b[0m  " {
		t.Fatalf("Pad(combined) = %q, want escapes ignored for width", got)
	}
}

func TestPaintThenPadVisibleWidth(t *testing.T) {
	p := Palette{enabled: true}
	got := Pad(p.Paint(StyleGreen, "✓"), 3)
	if !strings.HasPrefix(got, "\x1b[32m") || !strings.HasSuffix(got, "  ") {
		t.Fatalf("Pad(Paint(...)) = %q, want escapes around the glyph then two spaces", got)
	}
}
