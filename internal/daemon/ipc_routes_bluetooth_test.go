package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/log"
)

func bluetoothStatusHandler(env *transportEnv) *ipc.Handler {
	handler := ipc.NewHandler(nil, nil, nil)
	registerBluetoothRoutes(handler, env, context.Background())
	return handler
}

func decodeBluetoothStatus(t *testing.T, response ipc.Response) ipc.BluetoothStatusResponse {
	t.Helper()
	if !response.OK {
		t.Fatalf("response failed: code=%q error=%q", response.Code, response.Error)
	}
	var status ipc.BluetoothStatusResponse
	if err := json.Unmarshal(response.Data, &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestBluetoothStatusDisabled(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = false
	handler := bluetoothStatusHandler(&transportEnv{cfg: cfg, logger: log.Nop()})

	status := decodeBluetoothStatus(t, handler.HandleRequest(ipc.Request{Command: ipc.CmdBluetoothStatus}))
	if status.Enabled {
		t.Fatal("disabled transport reported enabled")
	}
	if status.Available || status.PowerOn {
		t.Fatalf("disabled transport reported state: %+v", status)
	}
	if status.Note == "" {
		t.Fatal("disabled transport has no explanatory note")
	}
	if status.Devices == nil || len(status.Devices) != 0 {
		t.Fatalf("disabled transport devices = %#v, want an empty list", status.Devices)
	}
}

func TestBluetoothStatusWithoutManager(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	handler := bluetoothStatusHandler(&transportEnv{cfg: cfg, logger: log.Nop()})

	status := decodeBluetoothStatus(t, handler.HandleRequest(ipc.Request{Command: ipc.CmdBluetoothStatus}))
	if !status.Enabled {
		t.Fatal("configured transport reported disabled")
	}
	if status.Available {
		t.Fatal("transport without a manager reported available")
	}
	if status.Note == "" {
		t.Fatal("transport without a manager has no explanatory note")
	}
	if status.Devices == nil {
		t.Fatal("transport without a manager returned a null device list")
	}
}

func TestBluetoothStatusEnabledAndSorted(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	fake := &fakeBluetoothManager{
		status: bluetooth.Status{
			Backend:   "test-backend",
			Available: true,
			PowerOn:   true,
			Devices: []bluetooth.PairedDevice{
				{Address: "BB:BB:BB:BB:BB:BB", Name: "Tablet", Paired: true},
				{Address: "AA:AA:AA:AA:AA:AA", Name: "Phone", Paired: true, Connected: true, LinkOwned: true},
			},
			LastDialError: "not_paired",
		},
	}
	handler := bluetoothStatusHandler(&transportEnv{cfg: cfg, logger: log.Nop(), bluetooth: fake})

	status := decodeBluetoothStatus(t, handler.HandleRequest(ipc.Request{Command: ipc.CmdBluetoothStatus}))
	if !status.Enabled || !status.Available || !status.PowerOn {
		t.Fatalf("status = %+v, want enabled/available/power-on", status)
	}
	if status.Backend != "test-backend" {
		t.Fatalf("backend = %q, want test-backend", status.Backend)
	}
	if len(status.Devices) != 2 {
		t.Fatalf("devices = %d, want 2", len(status.Devices))
	}
	if status.Devices[0].Address != "AA:AA:AA:AA:AA:AA" {
		t.Fatalf("devices are not sorted by address: %+v", status.Devices)
	}
	if status.Devices[0].Name != "Phone" || !status.Devices[0].Paired || !status.Devices[0].Connected {
		t.Fatalf("device fields lost: %+v", status.Devices[0])
	}
	if !status.Devices[0].LinkOwned {
		t.Fatalf("device link ownership lost: %+v", status.Devices[0])
	}
	if status.LastDialError != "not_paired" {
		t.Fatalf("last dial error = %q, want not_paired", status.LastDialError)
	}
}

func TestBluetoothStatusDropsRawDialErrorText(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	fake := &fakeBluetoothManager{
		status: bluetooth.Status{
			Backend:       "test-backend",
			Available:     true,
			PowerOn:       true,
			Devices:       []bluetooth.PairedDevice{},
			LastDialError: "dial AA:BB:CC:DD:EE:FF: permission denied",
		},
	}
	handler := bluetoothStatusHandler(&transportEnv{cfg: cfg, logger: log.Nop(), bluetooth: fake})

	status := decodeBluetoothStatus(t, handler.HandleRequest(ipc.Request{Command: ipc.CmdBluetoothStatus}))
	if status.LastDialError != "" {
		t.Fatalf("raw dial error leaked as %q, want dropped", status.LastDialError)
	}
}

func TestBluetoothStatusErrorMapping(t *testing.T) {
	cfg := config.Defaults()
	cfg.Bluetooth.Enabled = true
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"closed", errors.New("bluetooth: manager closed"), ipc.CodeInternal},
		{"unsupported", fmt.Errorf("no backend: %w", bluetooth.ErrUnsupported), ipc.CodeNotSupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := bluetoothStatusHandler(&transportEnv{
				cfg:       cfg,
				logger:    log.Nop(),
				bluetooth: &fakeBluetoothManager{statusErr: tc.err},
			})
			response := handler.HandleRequest(ipc.Request{Command: ipc.CmdBluetoothStatus})
			if response.OK {
				t.Fatal("status query error returned a successful response")
			}
			if response.Code != tc.code {
				t.Fatalf("code = %q, want %q", response.Code, tc.code)
			}
			if response.Error == "" {
				t.Fatal("error response has no message")
			}
		})
	}
}
