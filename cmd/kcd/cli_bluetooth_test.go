package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/termcolor"
)

func TestRenderBluetoothListDisabled(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled: false,
		Backend: "BlueZ",
		Devices: []ipc.BluetoothStatusDevice{},
	}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "disabled in config") {
		t.Fatalf("output = %q, want a disabled message", out.String())
	}
}

func TestRenderBluetoothListUnavailable(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: false,
		Backend:   "IOBluetooth",
		Note:      "Bluetooth profile is not registered; LAN remains active",
		Devices:   []ipc.BluetoothStatusDevice{},
	}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "not registered") {
		t.Fatalf("output = %q, want the daemon note", out.String())
	}
}

func TestRenderBluetoothListEmpty(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: true,
		Backend:   "BlueZ",
		Devices:   []ipc.BluetoothStatusDevice{},
	}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No paired OS Bluetooth devices found") {
		t.Fatalf("output = %q, want an empty-list message", out.String())
	}
}

func TestRenderBluetoothListTable(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: true,
		Backend:   "BlueZ",
		PowerOn:   true,
		Devices: []ipc.BluetoothStatusDevice{
			{Address: "AA:BB:CC:DD:EE:FF", Name: "Pixel", Paired: true, Connected: true},
			{Address: "11:22:33:44:55:66", Paired: true, Connected: false},
		},
	}, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"ADDRESS", "NAME", "PAIRED", "CONNECTED", "AA:BB:CC:DD:EE:FF", "Pixel", "yes", "11:22:33:44:55:66", "—"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestRenderBluetoothListShowsOptionalDialFields(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, &ipc.BluetoothStatusResponse{
		Enabled:       true,
		Available:     true,
		Backend:       "IOBluetooth",
		PowerOn:       true,
		LastDialError: "not_paired",
		Devices: []ipc.BluetoothStatusDevice{
			{Address: "AA:BB:CC:DD:EE:FF", Name: "Pixel", Paired: true, Connected: true, LinkOwned: true},
			{Address: "11:22:33:44:55:66", Paired: true, Connected: false},
		},
	}, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"Last dial error: not_paired", "LINK-OWNED"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestRenderBluetoothListJSON(t *testing.T) {
	var out bytes.Buffer
	status := &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: true,
		Backend:   "BlueZ",
		PowerOn:   true,
		Devices: []ipc.BluetoothStatusDevice{{
			Address: "AA:BB:CC:DD:EE:FF", Name: "Pixel", Paired: true, Connected: true,
		}},
	}
	if err := renderBluetoothList(&out, status, true); err != nil {
		t.Fatal(err)
	}
	var decoded ipc.BluetoothStatusResponse
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.Enabled || len(decoded.Devices) != 1 || decoded.Devices[0].Address != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("decoded = %+v", decoded)
	}
	for _, forbidden := range []string{"certificate", "cert_fp", "fingerprint", "password"} {
		if strings.Contains(strings.ToLower(out.String()), forbidden) {
			t.Errorf("JSON output leaks %q: %s", forbidden, out.String())
		}
	}
}

func bluetoothColorStatus() *ipc.BluetoothStatusResponse {
	return &ipc.BluetoothStatusResponse{
		Enabled:       true,
		Available:     true,
		Backend:       "BlueZ",
		PowerOn:       true,
		LastDialError: "not_paired",
		Devices: []ipc.BluetoothStatusDevice{
			{Address: "AA:BB:CC:DD:EE:FF", Name: "Pixel", Paired: true, Connected: true, LinkOwned: true},
			{Address: "11:22:33:44:55:66", Paired: true, Connected: false},
		},
	}
}

const wantBluetoothTablePlain = "Last dial error: not_paired\nADDRESS            NAME   PAIRED  CONNECTED  LINK-OWNED\nAA:BB:CC:DD:EE:FF  Pixel  yes     yes        yes\n11:22:33:44:55:66  —      yes     no         no\n"

const wantBluetoothTableNoLinkPlain = "ADDRESS            NAME   PAIRED  CONNECTED\nAA:BB:CC:DD:EE:FF  Pixel  yes     yes\n11:22:33:44:55:66  —      yes     no\n"

func TestRenderBluetoothListColorOffMatchesPlainGolden(t *testing.T) {
	var out bytes.Buffer
	if err := renderBluetoothList(&out, bluetoothColorStatus(), false); err != nil {
		t.Fatal(err)
	}
	if out.String() != wantBluetoothTablePlain {
		t.Fatalf("color-off output:\n%q\nwant:\n%q", out.String(), wantBluetoothTablePlain)
	}

	status := bluetoothColorStatus()
	status.LastDialError = ""
	status.Devices[0].LinkOwned = false
	status.Devices[1].LinkOwned = false
	out.Reset()
	if err := renderBluetoothListWithPalette(&out, status, false, termcolor.Palette{}); err != nil {
		t.Fatal(err)
	}
	if out.String() != wantBluetoothTableNoLinkPlain {
		t.Fatalf("color-off no-link output:\n%q\nwant:\n%q", out.String(), wantBluetoothTableNoLinkPlain)
	}
}

func TestRenderBluetoothListColorOn(t *testing.T) {
	pal := colorTestEnabledPalette(t)
	var out bytes.Buffer
	if err := renderBluetoothListWithPalette(&out, bluetoothColorStatus(), false, pal); err != nil {
		t.Fatal(err)
	}
	on := out.String()
	for _, want := range []string{
		"\x1b[2mADDRESS\x1b[0m",
		"\x1b[2mPAIRED\x1b[0m",
		"\x1b[2mLINK-OWNED\x1b[0m",
		"\x1b[33mnot_paired\x1b[0m",
		"\x1b[32myes\x1b[0m",
		"\x1b[2mno\x1b[0m",
	} {
		if !strings.Contains(on, want) {
			t.Errorf("color-on output missing %q:\n%q", want, on)
		}
	}
	for _, plain := range []string{"AA:BB:CC:DD:EE:FF", "11:22:33:44:55:66", "Pixel", "Last dial error: "} {
		if !strings.Contains(on, plain) {
			t.Errorf("color-on output should keep %q plain:\n%q", plain, on)
		}
	}
	stripped := stripANSIForColorTest(on)
	if stripped != wantBluetoothTablePlain {
		t.Fatalf("ansiStrip(color-on) != color-off:\ngot  %q\nwant %q", stripped, wantBluetoothTablePlain)
	}
	lines := strings.Split(strings.TrimSuffix(stripped, "\n"), "\n")
	offLines := strings.Split(strings.TrimSuffix(wantBluetoothTablePlain, "\n"), "\n")
	for i := range offLines {
		if utf8.RuneCountInString(lines[i]) != utf8.RuneCountInString(offLines[i]) {
			t.Errorf("line %d visible width = %d runes, want %d", i, utf8.RuneCountInString(lines[i]), utf8.RuneCountInString(offLines[i]))
		}
	}
	// Columns start at runes 19 (NAME), 26 (PAIRED), 34 (CONNECTED), 45 (LINK-OWNED).
	header := lines[1]
	if got := runeSlice(header, 19, 23); got != "NAME" {
		t.Errorf("header NAME cell at rune 19 = %q", got)
	}
	if got := runeSlice(header, 26, 32); got != "PAIRED" {
		t.Errorf("header PAIRED cell at rune 26 = %q", got)
	}
	if got := runeSlice(header, 34, 43); got != "CONNECTED" {
		t.Errorf("header CONNECTED cell at rune 34 = %q", got)
	}
	row := lines[2]
	if got := runeSlice(row, 26, 34); got != "yes     " {
		t.Errorf("PAIRED cell = %q, want padded %q", got, "yes     ")
	}
	if got := runeSlice(row, 34, 45); got != "yes        " {
		t.Errorf("CONNECTED cell = %q, want padded %q", got, "yes        ")
	}
	if got := runeSlice(lines[3], 45, 47); got != "no" {
		t.Errorf("LINK-OWNED cell = %q, want %q", got, "no")
	}

	out.Reset()
	if err := renderBluetoothListWithPalette(&out, bluetoothColorStatus(), true, pal); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Fatalf("JSON output must never be colored: %q", out.String())
	}
	var decoded ipc.BluetoothStatusResponse
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
}

// TestRenderBluetoothListColorOnLongName guards the two-renderer drift
// risk: with a name wider than the NAME column, the stripped color-on
// output must still equal the color-off output exactly.
func TestRenderBluetoothListColorOnLongName(t *testing.T) {
	status := &ipc.BluetoothStatusResponse{
		Enabled:   true,
		Available: true,
		Backend:   "BlueZ",
		PowerOn:   true,
		Devices: []ipc.BluetoothStatusDevice{
			{Address: "AA:BB:CC:DD:EE:FF", Name: "A very long device name exceeding column", Paired: true, Connected: true, LinkOwned: true},
			{Address: "11:22:33:44:55:66", Name: "x", Paired: false, Connected: false},
		},
	}
	var off bytes.Buffer
	if err := renderBluetoothListWithPalette(&off, status, false, termcolor.Palette{}); err != nil {
		t.Fatal(err)
	}
	var on bytes.Buffer
	if err := renderBluetoothListWithPalette(&on, status, false, colorTestEnabledPalette(t)); err != nil {
		t.Fatal(err)
	}
	if stripped := stripANSIForColorTest(on.String()); stripped != off.String() {
		t.Fatalf("ansiStrip(color-on) != color-off for long name:\ngot  %q\nwant %q", stripped, off.String())
	}
	if !strings.Contains(on.String(), "\x1b[") {
		t.Fatalf("expected color-on output to contain escapes: %q", on.String())
	}
}
