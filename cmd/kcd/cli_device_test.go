package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/testutil"
	"github.com/bethropolis/kcd/pkg/client"
	"github.com/urfave/cli/v3"
)

// startDeviceStub runs an IPC server whose devices route returns a fixed
// device list, plus a client wired to it.
func startDeviceStub(t *testing.T, devs []device.DeviceInfo) *client.Client {
	t.Helper()
	cl, _ := startDeviceStubWithSocket(t, devs)
	return cl
}

func startDeviceStubWithSocket(t *testing.T, devs []device.DeviceInfo) (*client.Client, string) {
	t.Helper()
	sockPath := testutil.ShortTempDir(t) + "/test.sock"
	logger := log.NewTest(t)

	devReg := device.NewRegistry(nil)
	for _, d := range devs {
		devReg.Add(device.NewDevice(d.ID, d.Name, "phone", logger))
	}

	handler := ipc.NewHandler(devReg, plugin.NewRegistry(logger), nil)
	handler.Register(ipc.CmdDevices, func(ipc.Request) ipc.Response {
		data, _ := json.Marshal(devs)
		return ipc.Response{OK: true, Data: data}
	})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = ipc.NewServer(sockPath, handler, logger).Listen(ctx) }()
	time.Sleep(100 * time.Millisecond)

	return &client.Client{SocketPath: sockPath, Timeout: 2 * time.Second}, sockPath
}

// resolveWithIO runs resolveDeviceWithIO against a fake client with the
// picker input injected, returning the picker output written to stderr.
func resolveWithIO(t *testing.T, cl *client.Client, stdin string, interactive bool, args ...string) (resolvedDevice, string, error) {
	t.Helper()
	var got resolvedDevice
	var resolveErr error
	var stderr bytes.Buffer
	cmd := &cli.Command{
		Action: func(ctx context.Context, cmd *cli.Command) error {
			got, resolveErr = resolveDeviceWithIO(cmd, cl, strings.NewReader(stdin), &stderr, interactive)
			return nil
		},
	}
	if err := cmd.Run(context.Background(), append([]string{"test"}, args...)); err != nil {
		t.Fatal(err)
	}
	return got, stderr.String(), resolveErr
}

func TestResolveDeviceID(t *testing.T) {
	paired := device.DeviceInfo{ID: "phone1", Name: "Phone", State: device.StatePaired, Connected: true}
	other := device.DeviceInfo{ID: "phone2", Name: "Tablet", State: device.StatePaired, Connected: true}
	unpaired := device.DeviceInfo{ID: "stranger", Name: "Stranger", State: device.StateUnpaired, Connected: true}

	tests := []struct {
		name    string
		devices []device.DeviceInfo
		want    string
		wantErr string
	}{
		{"single paired device auto-resolves", []device.DeviceInfo{paired}, "phone1", ""},
		{"unpaired devices are ignored", []device.DeviceInfo{unpaired}, "", "no paired connected devices"},
		{
			name:    "multiple devices require an explicit ID",
			devices: []device.DeviceInfo{paired, other},
			want:    "",
			// The error must name the candidates so the user can pick.
			wantErr: "Phone (phone1), Tablet (phone2)",
		},
		{"no devices errors", nil, "", "no paired connected devices"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cl := startDeviceStub(t, tc.devices)
			var got string
			var resolveErr error
			cmd := &cli.Command{
				Action: func(ctx context.Context, cmd *cli.Command) error {
					got, resolveErr = resolveDeviceID(cmd, cl)
					return nil
				},
			}
			_ = cmd.Run(context.Background(), []string{"test"})

			if tc.wantErr != "" {
				if resolveErr == nil {
					t.Fatalf("expected error containing %q, got nil (resolved %q)", tc.wantErr, got)
				}
				if !strings.Contains(resolveErr.Error(), tc.wantErr) {
					t.Errorf("error %q does not contain %q", resolveErr, tc.wantErr)
				}
				return
			}
			if resolveErr != nil {
				t.Fatalf("unexpected error: %v", resolveErr)
			}
			if got != tc.want {
				t.Errorf("resolved %q, want %q", got, tc.want)
			}
		})
	}
}

// An explicit positional always wins over auto-resolution, even when
// several devices are connected.
func TestResolveDeviceIDExplicitArgumentWins(t *testing.T) {
	cl := startDeviceStub(t, []device.DeviceInfo{
		{ID: "phone1", State: device.StatePaired, Connected: true},
		{ID: "phone2", State: device.StatePaired, Connected: true},
	})

	var got string
	var resolveErr error
	cmd := &cli.Command{
		Action: func(ctx context.Context, cmd *cli.Command) error {
			got, resolveErr = resolveDeviceID(cmd, cl)
			return nil
		},
	}
	if err := cmd.Run(context.Background(), []string{"test", "phone2"}); err != nil {
		t.Fatal(err)
	}
	if resolveErr != nil {
		t.Fatalf("unexpected error: %v", resolveErr)
	}
	if got != "phone2" {
		t.Errorf("resolved %q, want the explicit phone2", got)
	}
}

func TestResolveDeviceExplicitArgument(t *testing.T) {
	const (
		idRS4   = "abcdef1234567890abcdef1234567890"
		idTab   = "123456abcdef1234567890abcdef12"
		idOther = "999999aaaaaaaabbbbccccddddeeee"
	)
	paired := func(id, name string) device.DeviceInfo {
		return device.DeviceInfo{ID: id, Name: name, State: device.StatePaired, Connected: true}
	}

	tests := []struct {
		name    string
		devices []device.DeviceInfo
		arg     string
		want    resolvedDevice
		wantErr string
	}{
		{
			// A plausible full ID is returned verbatim, without a lookup,
			// so its name stays unknown here.
			name:    "full ID fast path",
			devices: []device.DeviceInfo{paired(idRS4, "itel RS4"), paired(idTab, "itel TAB")},
			arg:     idRS4,
			want:    resolvedDevice{ID: idRS4},
		},
		{
			name:    "unique prefix",
			devices: []device.DeviceInfo{paired(idRS4, "itel RS4"), paired(idTab, "itel TAB")},
			arg:     "abcdef1",
			want:    resolvedDevice{ID: idRS4, Name: "itel RS4"},
		},
		{
			name:    "unique name mixed case",
			devices: []device.DeviceInfo{paired(idRS4, "itel RS4"), paired(idTab, "itel TAB")},
			arg:     "ITEL rs4",
			want:    resolvedDevice{ID: idRS4, Name: "itel RS4"},
		},
		{
			name: "ambiguous name",
			devices: []device.DeviceInfo{
				paired(idRS4, "itel"),
				paired(idTab, "itel"),
			},
			arg:     "itel",
			wantErr: fmt.Sprintf("multiple devices match %q: itel (%s), itel (%s)", "itel", idTab, idRS4),
		},
		{
			name: "ambiguous prefix",
			devices: []device.DeviceInfo{
				paired("abcdef1111111111111111111111", "Phone A"),
				paired("abcdef2222222222222222222222", "Phone B"),
			},
			arg:     "abcdef",
			wantErr: "multiple devices match \"abcdef\": Phone A (abcdef1111111111111111111111), Phone B (abcdef2222222222222222222222)",
		},
		{
			name:    "unknown",
			devices: []device.DeviceInfo{paired(idRS4, "itel RS4")},
			arg:     "nosuchdevice",
			wantErr: `no device matches "nosuchdevice"`,
		},
		{
			name:    "short arg does not prefix-match",
			devices: []device.DeviceInfo{paired("xyz1234567890", "Phone")},
			arg:     "xyz",
			wantErr: `no device matches "xyz"`,
		},
		{
			name: "exact ID beats prefix",
			devices: []device.DeviceInfo{
				paired("abcdef", "Exact"),
				paired("abcdef1234567890", "Longer"),
			},
			arg:  "abcdef",
			want: resolvedDevice{ID: "abcdef", Name: "Exact"},
		},
		{
			name:    "prefix of unpaired device does not match",
			devices: []device.DeviceInfo{{ID: idOther, Name: "Stranger", State: device.StateUnpaired, Connected: true}},
			arg:     "999999",
			wantErr: `no device matches "999999"`,
		},
		{
			name:    "name of unpaired device does not match",
			devices: []device.DeviceInfo{{ID: idOther, Name: "Stranger", State: device.StateUnpaired, Connected: true}},
			arg:     "Stranger",
			wantErr: `no device matches "Stranger"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cl := startDeviceStub(t, tc.devices)
			got, _, err := resolveWithIO(t, cl, "", false, tc.arg)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (resolved %+v)", tc.wantErr, got)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error %q does not contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("resolved %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestResolveDeviceExplicitArgWhenDevicesFails(t *testing.T) {
	cl := &client.Client{
		SocketPath: testutil.ShortTempDir(t) + "/missing.sock",
		Timeout:    time.Second,
	}
	const fullID = "abcdef1234567890abcdef1234567890"
	got, _, err := resolveWithIO(t, cl, "", false, fullID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != (resolvedDevice{ID: fullID}) {
		t.Errorf("resolved %+v, want passthrough ID with no name", got)
	}

	// A non-full argument cannot be matched without the device list.
	if _, _, err := resolveWithIO(t, cl, "", false, "itel RS4"); err == nil {
		t.Errorf("expected error matching by name against an unreachable daemon, got nil")
	}
}

func TestResolveDeviceNoArg(t *testing.T) {
	const (
		idPhone  = "11111111111111111111111111111111"
		idTablet = "22222222222222222222222222222222"
	)
	devs := []device.DeviceInfo{
		{ID: idTablet, Name: "Tablet", State: device.StatePaired, Connected: true},
		{ID: idPhone, Name: "Phone", State: device.StatePaired, Connected: true},
		{ID: "33333333333333333333333333333333", Name: "Offline", State: device.StatePaired, Connected: false},
		{ID: "44444444444444444444444444444444", Name: "Stranger", State: device.StateUnpaired, Connected: true},
	}

	t.Run("no candidates errors", func(t *testing.T) {
		cl := startDeviceStub(t, devs[2:])
		_, _, err := resolveWithIO(t, cl, "", false)
		if err == nil || !strings.Contains(err.Error(), "no paired connected devices") {
			t.Errorf("err = %v, want no paired connected devices error", err)
		}
	})

	t.Run("single candidate resolves with name", func(t *testing.T) {
		cl := startDeviceStub(t, []device.DeviceInfo{devs[1], devs[2], devs[3]})
		got, _, err := resolveWithIO(t, cl, "", false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != (resolvedDevice{ID: idPhone, Name: "Phone"}) {
			t.Errorf("resolved %+v, want Phone", got)
		}
	})

	t.Run("several candidates non-TTY lists name (id)", func(t *testing.T) {
		cl := startDeviceStub(t, devs)
		_, stderr, err := resolveWithIO(t, cl, "", false)
		want := fmt.Sprintf("multiple devices connected (Phone (%s), Tablet (%s)) — pass a device ID", idPhone, idTablet)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want containing %q", err, want)
		}
		if stderr != "" {
			t.Errorf("stderr = %q, want empty without a picker", stderr)
		}
	})

	t.Run("several candidates TTY picker valid choice", func(t *testing.T) {
		cl := startDeviceStub(t, devs)
		got, stderr, err := resolveWithIO(t, cl, "2\n", true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// Candidates sort by name, so 1 is Phone and 2 is Tablet
		// regardless of the order the daemon listed them in.
		if got != (resolvedDevice{ID: idTablet, Name: "Tablet"}) {
			t.Errorf("resolved %+v, want Tablet", got)
		}
		if !strings.Contains(stderr, "1) Phone  2) Tablet") {
			t.Errorf("stderr = %q, want the numbered list", stderr)
		}
	})

	for _, tc := range []struct {
		name  string
		stdin string
	}{
		{"picker out of range", "3\n"},
		{"picker zero", "0\n"},
		{"picker non-numeric", "phone\n"},
		{"picker EOF", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cl := startDeviceStub(t, devs)
			_, stderr, err := resolveWithIO(t, cl, tc.stdin, true)
			if err == nil {
				t.Fatalf("expected error, got nil (stderr %q)", stderr)
			}
			if !strings.Contains(err.Error(), "between 1 and 2") {
				t.Errorf("err = %q, want it to mention the number of devices", err)
			}
			if !strings.Contains(stderr, "1) Phone") {
				t.Errorf("stderr = %q, want the numbered list printed before failing", stderr)
			}
		})
	}
}

func TestDeviceActionCmdNamesRecipient(t *testing.T) {
	const idRS4 = "abcdef1234567890abcdef1234567890"

	for _, tc := range []struct {
		name    string
		devices []device.DeviceInfo
		args    []string
		wantOut string
		wantID  string
	}{
		{
			name:    "names the recipient resolved by name",
			devices: []device.DeviceInfo{{ID: idRS4, Name: "itel RS4", State: device.StatePaired, Connected: true}},
			args:    []string{"itel RS4"},
			wantOut: "Ping sent to itel RS4\n",
			wantID:  idRS4,
		},
		{
			name:    "plain okMsg when the name is unknown",
			devices: []device.DeviceInfo{{ID: idRS4, State: device.StatePaired, Connected: true}},
			args:    []string{idRS4},
			wantOut: "Ping sent\n",
			wantID:  idRS4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, sockPath := startDeviceStubWithSocket(t, tc.devices)

			configHome := t.TempDir()
			configDir := filepath.Join(configHome, "kcd")
			if err := os.MkdirAll(configDir, 0o755); err != nil {
				t.Fatal(err)
			}
			cfg := fmt.Sprintf("socket_path = %q\n", sockPath)
			if err := os.WriteFile(filepath.Join(configDir, "kcd.toml"), []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_CONFIG_HOME", configHome)
			t.Setenv("KCD_CONFIG", filepath.Join(configDir, "kcd.toml"))

			var gotID string
			action := deviceActionCmd("ping", "Send a ping", "Ping sent", func(cl *client.Client, id string) error {
				gotID = id
				return nil
			})
			root := &cli.Command{
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "config", Sources: cli.EnvVars("KCD_CONFIG")},
				},
				Commands: []*cli.Command{action},
			}

			var runErr error
			out := captureStdout(t, func() {
				runErr = root.Run(context.Background(), append([]string{"kcd", "ping"}, tc.args...))
			})
			if runErr != nil {
				t.Fatalf("run: %v", runErr)
			}
			if out != tc.wantOut {
				t.Errorf("stdout = %q, want %q", out, tc.wantOut)
			}
			if gotID != tc.wantID {
				t.Errorf("action device ID = %q, want %q", gotID, tc.wantID)
			}
		})
	}
}
