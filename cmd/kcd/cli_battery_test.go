package main

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/termcolor"
	"github.com/bethropolis/kcd/internal/testutil"
	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

// startBatteryStub serves one paired device and a fixed battery reading.
func startBatteryStub(t *testing.T) *client.Client {
	t.Helper()

	sock := testutil.ShortTempDir(t) + "/battery.sock"
	logger := log.NewTest(t)

	devs := []device.DeviceInfo{
		{ID: "phone1", Name: "Phone", State: device.StatePaired, Connected: true},
	}
	devReg := device.NewRegistry(nil)
	for _, d := range devs {
		devReg.Add(device.NewDevice(d.ID, d.Name, "phone", logger))
	}

	h := ipc.NewHandler(devReg, plugin.NewRegistry(logger), nil)
	h.Register(ipc.CmdDevices, func(ipc.Request) ipc.Response {
		data, _ := json.Marshal(devs)
		return ipc.Response{OK: true, Data: data}
	})
	h.Register(ipc.CmdBattery, func(ipc.Request) ipc.Response {
		return ipc.Response{OK: true, Data: json.RawMessage(`{"charge":77,"charging":false}`)}
	})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = ipc.NewServer(sock, h, logger).Listen(ctx) }()
	time.Sleep(100 * time.Millisecond)

	return &client.Client{SocketPath: sock, Timeout: 2 * time.Second}
}

func runBatteryJSON(t *testing.T, cl *client.Client, args ...string) map[string]any {
	t.Helper()
	var out map[string]any
	raw := captureStdout(t, func() {
		cmd := &cli.Command{
			Flags: []cli.Flag{&cli.BoolFlag{Name: "json"}},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				return runBattery(cmd, cl)
			},
		}
		if err := cmd.Run(context.Background(), append([]string{"battery"}, args...)); err != nil {
			t.Fatalf("runBattery: %v", err)
		}
	})
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("output is not JSON: %q", raw)
	}
	return out
}

// With no positional the query runs against the auto-selected device, so the
// reported ID must be the resolved one rather than the empty raw argument.
func TestBatteryJSONReportsResolvedDeviceID(t *testing.T) {
	cl := startBatteryStub(t)
	out := runBatteryJSON(t, cl, "--json")
	if out["deviceId"] != "phone1" {
		t.Errorf("deviceId = %v, want the auto-resolved phone1", out["deviceId"])
	}
	if out["charge"] != float64(77) {
		t.Errorf("charge = %v, want 77", out["charge"])
	}
	if out["charging"] != false {
		t.Errorf("charging = %v, want false", out["charging"])
	}
}

func TestBatteryJSONExplicitID(t *testing.T) {
	cl := startBatteryStub(t)
	out := runBatteryJSON(t, cl, "--json", "phone1")
	if out["deviceId"] != "phone1" {
		t.Errorf("deviceId = %v, want phone1", out["deviceId"])
	}
}

func TestFormatBatteryLineColors(t *testing.T) {
	off := termcolor.Palette{}
	prev := termcolor.ModeNow()
	termcolor.SetMode(termcolor.ModeAlways)
	on := termcolor.For(os.Stdout)
	termcolor.SetMode(prev)
	strip := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString

	cases := []struct {
		name     string
		charge   int
		charging bool
		wantOff  string
		wantOn   string
	}{
		{name: "low at threshold", charge: 15, wantOff: "Battery: 15% (discharging)\n", wantOn: "Battery: \x1b[33m15%\x1b[0m (discharging)\n"},
		{name: "just above threshold", charge: 16, wantOff: "Battery: 16% (discharging)\n", wantOn: "Battery: 16% (discharging)\n"},
		{name: "charging not low", charge: 77, charging: true, wantOff: "Battery: 77% (charging)\n", wantOn: "Battery: 77% (charging)\n"},
	}
	for _, tc := range cases {
		if got := formatBatteryLine(off, tc.charge, tc.charging); got != tc.wantOff {
			t.Errorf("%s off = %q, want %q", tc.name, got, tc.wantOff)
		}
		gotOn := formatBatteryLine(on, tc.charge, tc.charging)
		if gotOn != tc.wantOn {
			t.Errorf("%s on = %q, want %q", tc.name, gotOn, tc.wantOn)
		}
		if got := strip(gotOn, ""); got != tc.wantOff {
			t.Errorf("%s stripped on = %q, want off %q", tc.name, got, tc.wantOff)
		}
	}
}
