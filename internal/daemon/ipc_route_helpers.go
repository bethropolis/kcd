package daemon

import (
	"encoding/json"
	"strings"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/plugin"
)

// hasDeviceID is implemented by IPC payloads that address a device.
// The methods live on the ipc payload types (see ipc/payload.go).
type hasDeviceID interface {
	GetDeviceID() string
}

// deviceRoute handles the decode → plugin → device preamble shared by most
// IPC handlers. Error strings match docs/IPC_PROTOCOL.md byte-for-byte.
func deviceRoute[P hasDeviceID, T plugin.Plugin](req ipc.Request, payload P, devices *device.Registry, plugins *plugin.Registry, pluginName string, action func(dev *device.Device, pl T) ipc.Response) ipc.Response {
	if err := json.Unmarshal(req.Payload, payload); err != nil {
		return ipc.Err(ipc.CodeInvalidPayload, "invalid payload", nil)
	}
	var pl T
	if pluginName != "" {
		p, ok := plugins.GetByName(pluginName)
		if !ok {
			return ipc.Err(ipc.CodePluginDisabled, strings.ToLower(pluginName)+" plugin not enabled", map[string]string{"plugin": pluginName})
		}
		typed, ok := p.(T)
		if !ok {
			return ipc.Err(ipc.CodePluginDisabled, strings.ToLower(pluginName)+" plugin not enabled", map[string]string{"plugin": pluginName})
		}
		pl = typed
	}
	dev, ok := devices.Get(payload.GetDeviceID())
	if !ok {
		return ipc.Err(ipc.CodeDeviceNotFound, "device not found", map[string]string{"deviceId": payload.GetDeviceID()})
	}
	if pluginName != "" && !plugins.DevicePluginEnabled(dev.ID(), pluginName) {
		return ipc.Err(ipc.CodePluginDisabledDevice, "plugin disabled for device",
			map[string]string{"deviceId": dev.ID(), "plugin": pluginName})
	}
	return action(dev, pl)
}

// pluginRoute handles the decode → plugin preamble for routes that do
// not address a single device (listings, global status).
func pluginRoute[P any, T plugin.Plugin](req ipc.Request, payload P, plugins *plugin.Registry, pluginName string, action func(pl T) ipc.Response) ipc.Response {
	if err := json.Unmarshal(req.Payload, payload); err != nil {
		return ipc.Err(ipc.CodeInvalidPayload, "invalid payload", nil)
	}
	var pl T
	if pluginName != "" {
		p, ok := plugins.GetByName(pluginName)
		if !ok {
			return ipc.Err(ipc.CodePluginDisabled, strings.ToLower(pluginName)+" plugin not enabled", map[string]string{"plugin": pluginName})
		}
		typed, ok := p.(T)
		if !ok {
			return ipc.Err(ipc.CodePluginDisabled, strings.ToLower(pluginName)+" plugin not enabled", map[string]string{"plugin": pluginName})
		}
		pl = typed
	} else {
		typed, ok := plugin.Lookup[T](plugins)
		if !ok {
			return ipc.Err(ipc.CodePluginDisabled, "plugin not enabled", nil)
		}
		pl = typed
	}
	return action(pl)
}

// jsonOK marshals v into a successful IPC response. Marshal failures
// are ignored, matching the previous inline behavior at every site.
func jsonOK(v any) ipc.Response {
	data, _ := json.Marshal(v)
	return ipc.Response{OK: true, Data: data}
}
