package main

import (
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/termcolor"
)

func TestParseColorMode(t *testing.T) {
	cases := []struct {
		value string
		want  termcolor.Mode
	}{
		{"", termcolor.ModeAuto},
		{"auto", termcolor.ModeAuto},
		{"always", termcolor.ModeAlways},
		{"never", termcolor.ModeNever},
	}
	for _, tc := range cases {
		got, err := parseColorMode(tc.value)
		if err != nil || got != tc.want {
			t.Errorf("parseColorMode(%q) = %v, %v; want %v, nil", tc.value, got, err, tc.want)
		}
	}
	if _, err := parseColorMode("sometimes"); err == nil {
		t.Error("parseColorMode(\"sometimes\") accepted, want error")
	}
}

func TestPrescanColorMode(t *testing.T) {
	defer termcolor.SetMode(termcolor.ModeAuto)
	prescanColorMode([]string{"--color=always", "doctor"})
	if termcolor.ModeNow() != termcolor.ModeAlways {
		t.Fatalf("after --color=always prescan mode = %v, want always", termcolor.ModeNow())
	}
	prescanColorMode([]string{"doctor", "--color", "never"})
	if termcolor.ModeNow() != termcolor.ModeNever {
		t.Fatalf("after --color never prescan mode = %v, want never", termcolor.ModeNow())
	}
	prescanColorMode([]string{"--color=bogus"})
	if termcolor.ModeNow() != termcolor.ModeNever {
		t.Fatalf("invalid prescan value changed mode to %v, want unchanged (never)", termcolor.ModeNow())
	}
}

func stripANSIForTest(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < '@' || s[j] > '~') {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
