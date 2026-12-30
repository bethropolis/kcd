package daemon

import (
	"encoding/json"
	"testing"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/battery"
	"github.com/bethropolis/kcd/internal/plugins/mpris"
	"github.com/bethropolis/kcd/internal/plugins/runcommand"
)

func TestOutboundRoutesRespectPerDevicePluginPolicy(t *testing.T) {
	logger := log.Nop()
	bus := events.NewBus(logger)
	plugins := plugin.NewRegistry(logger)
	plugins.Register(runcommand.NewRunCommandPlugin(nil, nil, bus, logger))
	plugins.Register(battery.NewBatteryPlugin(config.BatteryConfig{}, bus, logger))
	plugins.Register(mpris.NewMPRISPlugin(nil, bus, false, config.MPRISConfig{}, logger))
	plugins.SetDevicePluginPolicy(func(deviceID, pluginName string) bool {
		if deviceID != "dev1" {
			return true
		}
		switch pluginName {
		case "RunCommand", "Battery", "MPRIS":
			return false
		}
		return true
	})

	devices := device.NewRegistry(bus)
	devices.Add(device.NewDevice("dev1", "Phone", "phone", logger))

	handler := ipc.NewHandler(devices, plugins, bus)
	registerRunCommandRoutes(handler, devices, plugins)
	registerBatteryRoutes(handler, devices, plugins)
	registerMprisRoutes(handler, devices, plugins)

	cases := []struct {
		name string
		req  ipc.Request
	}{
		{"run exec", ipc.Request{Command: ipc.CmdRunExec, Payload: json.RawMessage(`{"deviceId":"dev1","key":"x"}`)}},
		{"battery", ipc.Request{Command: ipc.CmdBattery, Payload: json.RawMessage(`{"deviceId":"dev1"}`)}},
		{"mpris action", ipc.Request{Command: ipc.CmdMprisAction, Payload: json.RawMessage(`{"deviceId":"dev1","player":"x","action":"Play"}`)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := handler.HandleRequest(tc.req)
			if resp.OK || resp.Code != ipc.CodePluginDisabledDevice {
				t.Fatalf("response = %+v, want plugin_disabled_for_device", resp)
			}
			var details map[string]string
			if err := json.Unmarshal(resp.Details, &details); err != nil {
				t.Fatalf("decode details: %v", err)
			}
			if details["deviceId"] != "dev1" {
				t.Fatalf("details = %v, want deviceId dev1", details)
			}
		})
	}

	// Remote listing must not query (or report) the disabled device; with
	// the only device opted out it returns an empty player list.
	resp := handler.HandleRequest(ipc.Request{Command: ipc.CmdMprisRemote})
	if !resp.OK {
		t.Fatalf("mpris remote response = %+v, want ok with empty list", resp)
	}
	var remote ipc.MprisRemoteResponse
	if err := json.Unmarshal(resp.Data, &remote); err != nil {
		t.Fatal(err)
	}
	if len(remote.Players) != 0 {
		t.Fatalf("remote players = %+v, want none for disabled device", remote.Players)
	}
}
