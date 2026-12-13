// Package termcolor decides whether CLI output may carry ANSI color and
// applies it. It is stdlib-only and knows nothing about kcd's printers.
package termcolor

import (
	"os"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// Style is a set of SGR attributes. Only the subtle 16-color range is
// used; styles compose with | (for example StyleBold|StyleCyan).
type Style int

const (
	StyleBold Style = 1 << iota
	StyleDim
	StyleRed
	StyleGreen
	StyleYellow
	StyleCyan
)

const allStyles = StyleBold | StyleDim | StyleRed | StyleGreen | StyleYellow | StyleCyan

func (s Style) codes() []string {
	var out []string
	if s&StyleBold != 0 {
		out = append(out, "1")
	}
	if s&StyleDim != 0 {
		out = append(out, "2")
	}
	if s&StyleRed != 0 {
		out = append(out, "31")
	}
	if s&StyleGreen != 0 {
		out = append(out, "32")
	}
	if s&StyleYellow != 0 {
		out = append(out, "33")
	}
	if s&StyleCyan != 0 {
		out = append(out, "36")
	}
	return out
}

// Mode is the user-selected color policy from the --color flag.
type Mode int

const (
	ModeAuto Mode = iota
	ModeAlways
	ModeNever
)

var currentMode atomic.Int32

// SetMode records the process-wide color policy. Call once, before any
// printer runs.
func SetMode(m Mode) {
	currentMode.Store(int32(m))
}

// ModeNow returns the recorded policy.
func ModeNow() Mode {
	return Mode(currentMode.Load())
}

// Detect reports whether color is enabled for one stream. First match
// wins: explicit mode, NO_COLOR, CLICOLOR_FORCE, CLICOLOR=0 or a dumb/empty
// TERM, then the terminal check.
func Detect(env func(string) string, isTTY bool, mode Mode) bool {
	switch mode {
	case ModeNever:
		return false
	case ModeAlways:
		return true
	}
	if env("NO_COLOR") != "" {
		return false
	}
	if force := env("CLICOLOR_FORCE"); force != "" && force != "0" {
		return true
	}
	if env("CLICOLOR") == "0" {
		return false
	}
	if term := env("TERM"); term == "" || term == "dumb" {
		return false
	}
	return isTTY
}

// Palette carries one stream's decision.
type Palette struct {
	enabled bool
}

// IsTerminal reports whether f is a terminal, using the stdlib character
// device signal so no extra dependency is needed.
func IsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// For resolves color for w under the recorded mode.
func For(w *os.File) Palette {
	return Palette{enabled: Detect(os.Getenv, IsTerminal(w), ModeNow())}
}

// Enabled reports whether Paint changes text.
func (p Palette) Enabled() bool {
	return p.enabled
}

// Paint wraps text in style's SGR sequence, or returns it unchanged when
// color is disabled (or the style is unknown or text is empty).
func (p Palette) Paint(style Style, text string) string {
	if !p.enabled || text == "" || style == 0 || style&^allStyles != 0 {
		return text
	}
	return "\x1b[" + strings.Join(style.codes(), ";") + "m" + text + "\x1b[0m"
}

// Pad appends spaces until text's visible rune width reaches width. ANSI
// escape sequences in text do not count toward the width.
func Pad(text string, width int) string {
	visible := visibleWidth(text)
	if visible >= width {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	for i := visible; i < width; i++ {
		b.WriteByte(' ')
	}
	return b.String()
}

func visibleWidth(s string) int {
	width := 0
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			// CSI sequence: skip through the final byte (@ through ~).
			j := i + 2
			for j < len(s) && (s[j] < '@' || s[j] > '~') {
				j++
			}
			i = j + 1
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		width++
	}
	return width
}
