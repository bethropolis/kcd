package daemon

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/ipc"
)

// registerBluetoothRoutes exposes the daemon-owned Bluetooth snapshot. It is
// registered unconditionally so a disabled or unavailable transport returns an
// explanatory response instead of unknown_command.
func registerBluetoothRoutes(handler *ipc.Handler, env *transportEnv, ctx context.Context) {
	handler.Register(ipc.CmdBluetoothStatus, func(ipc.Request) ipc.Response {
		return env.bluetoothStatusResponse(ctx)
	})
}

func (env *transportEnv) bluetoothStatusResponse(ctx context.Context) ipc.Response {
	response := ipc.BluetoothStatusResponse{
		Backend: bluetooth.Backend(),
		Devices: []ipc.BluetoothStatusDevice{},
	}
	if env.cfg != nil {
		response.Enabled = env.cfg.Bluetooth.Enabled
	}
	if !response.Enabled {
		response.Note = "Bluetooth is disabled in config"
		return jsonOK(response)
	}
	if env.bluetooth == nil {
		if response.Backend == "unsupported" {
			response.Note = "Bluetooth transport is unsupported on this platform; LAN remains active"
		} else {
			response.Note = "Bluetooth transport is not available; LAN remains active"
		}
		return jsonOK(response)
	}

	// Bound the platform query: a wedged bluetoothd must not leak this
	// handler goroutine per poll.
	statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status, err := env.bluetooth.Status(statusCtx)
	if err != nil {
		code := ipc.CodeInternal
		if errors.Is(err, bluetooth.ErrUnsupported) {
			code = ipc.CodeNotSupported
		}
		return ipc.Err(code, "bluetooth status unavailable: "+err.Error(), nil)
	}
	response.Available = status.Available
	if status.Backend != "" {
		response.Backend = status.Backend
	}
	response.PowerOn = status.PowerOn
	response.LastDialError = bluetoothDialErrorClass(status.LastDialError)
	response.Devices = make([]ipc.BluetoothStatusDevice, 0, len(status.Devices))
	for _, device := range status.Devices {
		response.Devices = append(response.Devices, ipc.BluetoothStatusDevice{
			Address:   device.Address,
			Name:      device.Name,
			Paired:    device.Paired,
			Connected: device.Connected,
			LinkOwned: device.LinkOwned,
		})
	}
	// The manager already sorts, but clients rely on stable ordering even if a
	// future backend returns a different order.
	sort.Slice(response.Devices, func(i, j int) bool {
		return response.Devices[i].Address < response.Devices[j].Address
	})
	switch {
	case !response.Available:
		response.Note = "Bluetooth profile is not registered; LAN remains active"
	case !response.PowerOn:
		response.Note = "Bluetooth controller is powered off"
	}
	return jsonOK(response)
}

// bluetoothDialErrorClass accepts only a bare class label. Raw wrapped errors
// contain spaces, punctuation and peer addresses, so anything else is dropped
// rather than forwarded: status is readable on the primary socket by any local
// client, and a backend mis-populating the field must not leak peer data.
func bluetoothDialErrorClass(class string) string {
	if len(class) == 0 || len(class) > 32 {
		return ""
	}
	for _, r := range class {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return ""
		}
	}
	return class
}
