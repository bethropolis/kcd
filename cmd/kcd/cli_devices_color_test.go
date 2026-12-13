package main

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/termcolor"
)

var ansiRegexp = regexp.MustCompile("\x1b\\[[0-9;]*m")

func stripANSIForColorTest(s string) string {
	return ansiRegexp.ReplaceAllString(s, "")
}

func colorTestEnabledPalette(t *testing.T) termcolor.Palette {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	termcolor.SetMode(termcolor.ModeAlways)
	t.Cleanup(func() {
		termcolor.SetMode(termcolor.ModeAuto)
		w.Close()
		r.Close()
	})
	return termcolor.For(w)
}

func runeSlice(s string, start, end int) string {
	runes := []rune(s)
	return string(runes[start:end])
}

func colorTestDevices() []device.DeviceInfo {
	return []device.DeviceInfo{
		{ID: "11111111-1111-1111-1111-111111111111", Name: "Pixel", Type: "phone", State: device.StatePaired, Connected: true, Transport: "tcp", LastIP: "192.168.1.20", LastPort: 1716},
		{ID: "22222222-2222-2222-2222-222222222222", Name: "Old Phone", Type: "phone", State: device.StateUnpaired, Connected: false},
		{ID: "33333333-3333-3333-3333-333333333333", Name: "Pending", Type: "tablet", State: device.StatePairRequested, Connected: false, Transport: "tcp", LastIP: "10.0.0.2", LastPort: 1716},
		{ID: "44444444-4444-4444-4444-444444444444", Name: "PeerReq", Type: "phone", State: device.StatePairRequestedByPeer, Connected: true, Transport: "bluetooth", BluetoothAddress: "AA:BB:CC:DD:EE:FF"},
	}
}

const wantDeviceTablePlain = "DEVICE ID                            NAME                 TYPE     STATE      CONNECTED  TRANSPORT  ADDRESS\n------------------------------------------------------------------------------------------------------------------------------\n11111111-1111-1111-1111-111111111111 Pixel                phone    PAIRED     true       tcp        192.168.1.20:1716\n22222222-2222-2222-2222-222222222222 Old Phone            phone    UNPAIRED   false      —          —\n33333333-3333-3333-3333-333333333333 Pending              tablet   PAIR_REQUESTED false      tcp        10.0.0.2:1716\n44444444-4444-4444-4444-444444444444 PeerReq              phone    PAIR_REQUESTED_BY_PEER true       bluetooth  bt:AA:BB:CC:DD:EE:FF\n"

func TestRenderDeviceTableColorOffMatchesPlainGolden(t *testing.T) {
	var out bytes.Buffer
	renderDeviceTable(&out, colorTestDevices(), termcolor.Palette{})
	if out.String() != wantDeviceTablePlain {
		t.Fatalf("color-off output:\n%q\nwant:\n%q", out.String(), wantDeviceTablePlain)
	}
	out.Reset()
	renderDeviceTable(&out, nil, termcolor.Palette{})
	if out.String() != "No devices found.\n" {
		t.Fatalf("empty color-off output = %q, want exact plain line", out.String())
	}
}

func TestRenderDeviceTableColorOn(t *testing.T) {
	pal := colorTestEnabledPalette(t)
	if !pal.Enabled() {
		t.Fatal("enabled palette helper returned a disabled palette")
	}
	var out bytes.Buffer
	renderDeviceTable(&out, colorTestDevices(), pal)
	on := out.String()
	for _, want := range []string{
		"\x1b[2mDEVICE ID\x1b[0m",
		"\x1b[2mSTATE\x1b[0m",
		"\x1b[2m----",
		"\x1b[32mPAIRED\x1b[0m",
		"\x1b[2mUNPAIRED\x1b[0m",
		"\x1b[33mPAIR_REQUESTED\x1b[0m",
		"\x1b[33mPAIR_REQUESTED_BY_PEER\x1b[0m",
		"\x1b[32mtrue\x1b[0m",
		"\x1b[2mfalse\x1b[0m",
	} {
		if !strings.Contains(on, want) {
			t.Errorf("color-on output missing %q:\n%q", want, on)
		}
	}
	for _, plain := range []string{"11111111-1111-1111-1111-111111111111", "192.168.1.20:1716", "bt:AA:BB:CC:DD:EE:FF", "Pixel"} {
		if !strings.Contains(on, plain) {
			t.Errorf("color-on output should keep copyable value %q plain:\n%q", plain, on)
		}
	}
	stripped := stripANSIForColorTest(on)
	if stripped != wantDeviceTablePlain {
		t.Fatalf("ansiStrip(color-on) != color-off:\ngot  %q\nwant %q", stripped, wantDeviceTablePlain)
	}
	offLines := strings.Split(strings.TrimSuffix(wantDeviceTablePlain, "\n"), "\n")
	onLines := strings.Split(strings.TrimSuffix(stripped, "\n"), "\n")
	if len(onLines) != len(offLines) {
		t.Fatalf("line count = %d, want %d", len(onLines), len(offLines))
	}
	for i := range offLines {
		if utf8.RuneCountInString(onLines[i]) != utf8.RuneCountInString(offLines[i]) {
			t.Errorf("line %d visible width = %d runes, want %d", i, utf8.RuneCountInString(onLines[i]), utf8.RuneCountInString(offLines[i]))
		}
	}
	// STATE starts at rune 67 and CONNECTED at rune 78 in every row.
	if got := runeSlice(onLines[2], 67, 77); got != "PAIRED    " {
		t.Errorf("paired STATE cell = %q, want padded %q", got, "PAIRED    ")
	}
	if got := runeSlice(onLines[2], 78, 88); got != "true      " {
		t.Errorf("paired CONNECTED cell = %q, want padded %q", got, "true      ")
	}
	if got := runeSlice(onLines[3], 67, 77); got != "UNPAIRED  " {
		t.Errorf("unpaired STATE cell = %q, want padded %q", got, "UNPAIRED  ")
	}
	if got := runeSlice(onLines[3], 78, 88); got != "false     " {
		t.Errorf("unpaired CONNECTED cell = %q, want padded %q", got, "false     ")
	}

	out.Reset()
	renderDeviceTable(&out, nil, pal)
	if out.String() != "No devices found.\n" {
		t.Fatalf("empty color-on output = %q, want exact plain line with no escapes", out.String())
	}
}

func TestPrintDeviceTableWrapperStillPlainWhenDisabled(t *testing.T) {
	termcolor.SetMode(termcolor.ModeNever)
	t.Cleanup(func() { termcolor.SetMode(termcolor.ModeAuto) })
	out := captureStdout(t, func() { printDeviceTable(colorTestDevices()) })
	if out != wantDeviceTablePlain {
		t.Fatalf("printDeviceTable with color never:\n%q\nwant:\n%q", out, wantDeviceTablePlain)
	}
}
