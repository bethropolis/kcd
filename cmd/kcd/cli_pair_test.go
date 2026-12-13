package main

import (
	"errors"
	"os"
	"regexp"
	"testing"

	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/termcolor"
)

func TestNormalizeFingerprint(t *testing.T) {
	cases := []struct{ in, want string }{
		{"abcdef1234", "abcdef1234"},
		{"AB:CD:EF:12:34", "abcdef1234"},
		{"ab cd ef 12 34", "abcdef1234"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := normalizeFingerprint(tc.in); got != tc.want {
			t.Errorf("normalizeFingerprint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCheckPairCandidate(t *testing.T) {
	fp := "aa:bb:cc:dd"
	candidate := &ipc.PairListenResult{DeviceID: "dev1", Fingerprint: "aabbccdd"}
	known := map[string]bool{"dev1": true}

	if err := checkPairCandidate("", false, candidate, nil); err != nil {
		t.Errorf("no constraints should accept: %v", err)
	}
	if err := checkPairCandidate(fp, false, candidate, nil); err != nil {
		t.Errorf("matching fingerprint should accept: %v", err)
	}
	if err := checkPairCandidate("00:11:22:33", false, candidate, nil); err == nil {
		t.Error("mismatched fingerprint should refuse")
	}
	if err := checkPairCandidate(fp, false, &ipc.PairListenResult{DeviceID: "dev1"}, nil); err == nil {
		t.Error("missing candidate fingerprint should refuse when one is expected")
	}
	if err := checkPairCandidate("", true, candidate, known); err != nil {
		t.Errorf("known device should accept with known-only: %v", err)
	}
	if err := checkPairCandidate("", true, &ipc.PairListenResult{DeviceID: "stranger"}, known); err == nil {
		t.Error("unknown device should refuse with known-only")
	}
	// Nil known set behaves as "nothing known".
	if err := checkPairCandidate("", true, candidate, nil); err == nil {
		t.Error("empty known set should refuse with known-only")
	}
}

func TestPairResultLineColors(t *testing.T) {
	off := termcolor.Palette{}
	prev := termcolor.ModeNow()
	termcolor.SetMode(termcolor.ModeAlways)
	on := termcolor.For(os.Stdout)
	termcolor.SetMode(prev)
	strip := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString

	cases := []struct {
		name string
		off  string
		on   string
	}{
		{
			name: "paired",
			off:  "Paired with Pixel 8 Pro (dev1)\n",
			on:   "\x1b[32mPaired\x1b[0m with Pixel 8 Pro (dev1)\n",
		},
		{
			name: "refusing",
			off:  "Refusing candidate: candidate dev1 is not in the known-devices file (--known-only)\n",
			on:   "\x1b[31mRefusing\x1b[0m candidate: candidate dev1 is not in the known-devices file (--known-only)\n",
		},
		{
			name: "rejected",
			off:  "Rejected pairing request\n",
			on:   "\x1b[31mRejected\x1b[0m pairing request\n",
		},
	}
	renders := []func(termcolor.Palette) string{
		func(p termcolor.Palette) string { return formatPairedWithLine(p, "Pixel 8 Pro", "dev1") },
		func(p termcolor.Palette) string {
			return formatRefusingCandidateLine(p, errors.New("candidate dev1 is not in the known-devices file (--known-only)"))
		},
		func(p termcolor.Palette) string { return formatRejectedPairingLine(p) },
	}
	for i, tc := range cases {
		if got := renders[i](off); got != tc.off {
			t.Errorf("%s off = %q, want %q", tc.name, got, tc.off)
		}
		if got := renders[i](on); got != tc.on {
			t.Errorf("%s on = %q, want %q", tc.name, got, tc.on)
		}
		if got := strip(renders[i](on), ""); got != tc.off {
			t.Errorf("%s stripped on = %q, want off %q", tc.name, got, tc.off)
		}
	}
}
