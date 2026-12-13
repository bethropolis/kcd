package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/termcolor"
)

func TestFormatStatus(t *testing.T) {
	st := &ipc.StatusResponse{
		Version:        "v1.19.0",
		UptimeHuman:    "2h 14m",
		SocketPath:     "/run/user/1000/kcd/kcd.sock",
		ConfigPath:     "/home/user/.config/kcd/kcd.toml",
		TCPPort:        1716,
		Plugins:        []string{"Pair", "Battery"},
		DeviceCount:    2,
		ConnectedCount: 1,
		Devices: []ipc.StatusDevice{
			{
				ID: "a1b2c3d4_e5f6_7890_abcd_ef1234567890", Name: "Pixel 8 Pro",
				Type: "phone", State: "PAIRED", Connected: true,
				Addr:     "192.0.2.10:1716",
				Battery:  &ipc.StatusBattery{Charge: 78, Charging: true},
				LastSeen: time.Now().Add(-3 * time.Second).UTC().Format(time.RFC3339),
			},
			{
				ID: "deadbeef_0000_0000_0000_000000000000", Name: "Old Laptop",
				Type: "laptop", State: "UNPAIRED", Connected: false,
			},
		},
	}
	out := formatStatusWithPalette(st, termcolor.Palette{})
	for _, want := range []string{
		"kcd v1.19.0 (up 2h 14m)",
		"\nSocket:   /run/user/1000/kcd/kcd.sock",
		"Listen:   tcp :1716",
		"\nDevices:  2 known, 1 connected",
		"Pixel 8 Pro", "a1b2c3d4", "PAIRED", "192.0.2.10:1716", "78%+",
		"Old Laptop", "UNPAIRED", "—", "never",
		"Plugins (2): Pair, Battery",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestFormatStatusColorGolden(t *testing.T) {
	st := &ipc.StatusResponse{
		Version:        "v1.19.0",
		UptimeHuman:    "2h 14m",
		SocketPath:     "/run/user/1000/kcd/kcd.sock",
		ConfigPath:     "/home/user/.config/kcd/kcd.toml",
		TCPPort:        1716,
		Plugins:        []string{"Pair", "Battery"},
		DeviceCount:    2,
		ConnectedCount: 1,
		Devices: []ipc.StatusDevice{
			{
				ID: "a1b2c3d4_e5f6_7890_abcd_ef1234567890", Name: "Pixel 8 Pro",
				Type: "phone", State: "PAIRED", Connected: true,
				Addr:    "192.0.2.10:1716",
				Battery: &ipc.StatusBattery{Charge: 78, Charging: true},
			},
			{
				ID: "deadbeef_0000_0000_0000_000000000000", Name: "Old Laptop",
				Type: "laptop", State: "UNPAIRED", Connected: false,
			},
		},
	}
	off := termcolor.Palette{}
	prev := termcolor.ModeNow()
	termcolor.SetMode(termcolor.ModeAlways)
	on := termcolor.For(os.Stdout)
	termcolor.SetMode(prev)
	strip := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString

	wantOff := "kcd v1.19.0 (up 2h 14m)\n" +
		"\nSocket:   /run/user/1000/kcd/kcd.sock\n" +
		"Config:   /home/user/.config/kcd/kcd.toml\n" +
		"Listen:   tcp :1716\n" +
		"\nDevices:  2 known, 1 connected\n" +
		"NAME         ID        TYPE    STATE     ADDR             BATTERY  LAST SEEN\n" +
		"Pixel 8 Pro  a1b2c3d4  phone   PAIRED    192.0.2.10:1716  78%+     never\n" +
		"Old Laptop   deadbeef  laptop  UNPAIRED  —                —        never\n" +
		"\nPlugins (2): Pair, Battery\n"
	if got := formatStatusWithPalette(st, off); got != wantOff {
		t.Fatalf("off = %q, want %q", got, wantOff)
	}
	gotOn := formatStatusWithPalette(st, on)
	for _, want := range []string{
		"\x1b[32mPAIRED\x1b[0m",
		"\x1b[2mUNPAIRED\x1b[0m",
		"\x1b[2mSocket:\x1b[0m",
		"\x1b[2mDevices:\x1b[0m",
		"\x1b[2mNAME\x1b[0m",
	} {
		if !strings.Contains(gotOn, want) {
			t.Errorf("on missing %q:\n%q", want, gotOn)
		}
	}
	if strings.Contains(gotOn, "\x1b[32ma1b2c3d4") || strings.Contains(gotOn, "m192.0.2.10") {
		t.Errorf("on colors a copyable ID or address:\n%q", gotOn)
	}
	if got := strip(gotOn, ""); got != wantOff {
		t.Errorf("stripped on = %q, want off %q", got, wantOff)
	}
	if got, want := paintStatusState(on, "PAIR_REQUESTED_BY_PEER"), "\x1b[33mPAIR_REQUESTED_BY_PEER\x1b[0m"; got != want {
		t.Errorf("pending state on = %q, want %q", got, want)
	}
	if got := paintStatusState(off, "PAIR_REQUESTED_BY_PEER"); got != "PAIR_REQUESTED_BY_PEER" {
		t.Errorf("pending state off = %q, want plain", got)
	}
}

func TestFormatSeenAge(t *testing.T) {
	if got := formatSeenAge(""); got != "never" {
		t.Errorf("empty = %q, want never", got)
	}
	if got := formatSeenAge("not-a-time"); got != "not-a-time" {
		t.Errorf("garbage = %q, want passthrough", got)
	}
	if got := formatSeenAge(time.Now().Add(-90 * time.Second).UTC().Format(time.RFC3339)); got != "1m ago" {
		t.Errorf("90s = %q, want 1m ago", got)
	}
}
