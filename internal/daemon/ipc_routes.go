package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/discovery"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/mpris"
	"github.com/bethropolis/kcd/internal/protocol"
)

func eventNames(types []events.EventType) []string {
	names := make([]string, len(types))
	for i, typ := range types {
		names[i] = string(typ)
	}
	return names
}

func registerIPCRoutes(handler *ipc.Handler, env *transportEnv, bc *discovery.BroadcasterController, ctx context.Context, startedAt time.Time) {
	cfg := env.cfg
	devices := env.devices
	plugins := env.plugins
	logger := env.logger
	handler.Register(ipc.CmdConfigGet, func(req ipc.Request) ipc.Response {
		var payload ipc.ConfigGetPayload
		if len(req.Payload) > 0 {
			if err := json.Unmarshal(req.Payload, &payload); err != nil {
				return ipc.Err(ipc.CodeInvalidPayload, "invalid payload", nil)
			}
		}
		values := configAPIValuesForEnv(env)
		if len(payload.Keys) > 0 {
			selected := make(map[string]any, len(payload.Keys))
			for _, key := range payload.Keys {
				if value, ok := values[key]; ok {
					selected[key] = value
				}
			}
			values = selected
		}
		data, _ := json.Marshal(values)
		return ipc.Response{OK: true, Data: data}
	})
	handler.Register(ipc.CmdConfigSchema, func(req ipc.Request) ipc.Response {
		data, _ := json.Marshal(configAPISchema())
		return ipc.Response{OK: true, Data: data}
	})

	handler.Register(ipc.CmdHello, func(req ipc.Request) ipc.Response {
		var payload ipc.HelloPayload
		if len(req.Payload) > 0 {
			if err := json.Unmarshal(req.Payload, &payload); err != nil {
				return ipc.Response{OK: false, Error: "invalid payload"}
			}
		}
		pluginState := make(map[string]bool)
		for _, name := range []string{"Pair", "Battery", "Clipboard", "Notification", "Share", "RunCommand", "MPRIS", "Ping", "Telephony", "Connectivity", "Mousepad", "SFTP", "FindMyPhone", "LockDevice", "SystemVolume", "SMS", "Contacts", "Presenter", "FindThisDevice", "RemoteSystemVolume", "Digitizer"} {
			pluginState[name] = cfg.PluginEnabledForDevice("", name)
		}
		registered := make(map[string]bool)
		for _, p := range plugins.All() {
			pluginState[p.Name()] = true
			registered[p.Name()] = true
		}
		// Digitizer is never registered on macOS (setupPlugins skips it:
		// uinput tablets are Linux-only), so its seeded config value must
		// not advertise it there.
		pluginState["Digitizer"] = registered["Digitizer"]
		data, err := json.Marshal(ipc.HelloResponse{
			APIVersion:    ipc.APIVersion,
			DaemonVersion: Version,
			Commands:      handler.Commands(),
			Events:        events.AllTypes(),
			OptInEvents:   eventNames(events.OptInOnly()),
			Plugins:       pluginState,
			Features:      []string{"errorCodes", "keepAlive", "watchResume", "config", "schemas", "watchHandles"},
		})
		if err != nil {
			return ipc.Response{OK: false, Error: "failed to build capability response"}
		}
		return ipc.Response{OK: true, Data: data}
	})

	if cfg.Plugins.Battery {
		registerBatteryRoutes(handler, devices, plugins)
	}
	if cfg.Plugins.Connectivity {
		registerConnectivityRoutes(handler, devices, plugins)
	}
	if cfg.Plugins.Clipboard {
		registerClipboardRoutes(handler, devices, plugins)
	}
	if cfg.Plugins.Contacts {
		registerContactsRoutes(handler, devices, plugins)
	}
	if cfg.Plugins.RunCommand {
		registerRunCommandRoutes(handler, devices, plugins)
	}
	if cfg.Plugins.Share {
		registerShareRoutes(handler, devices, plugins)
	}
	if cfg.Plugins.SFTP {
		registerSftpRoutes(handler, devices, plugins)
	}
	registerCommRoutes(handler, cfg, devices, plugins)
	registerDeviceRoutes(handler, cfg, devices, plugins)
	registerBluetoothRoutes(handler, env, ctx)
	if cfg.Plugins.MPRIS {
		registerMprisRoutes(handler, devices, plugins)
	}
	if cfg.Plugins.RemoteSystemVolume {
		registerRemoteVolumeRoutes(handler, devices, plugins)
	}

	handler.Register(ipc.CmdConnect, func(req ipc.Request) ipc.Response {
		var p ipc.ConnectPayload
		if err := json.Unmarshal(req.Payload, &p); err != nil {
			return ipc.Response{OK: false, Error: "invalid payload"}
		}
		if (p.IP == "") == (p.Bluetooth == "") {
			return ipc.Response{OK: false, Error: "exactly one of ip or bluetooth is required"}
		}
		if p.Bluetooth != "" {
			if err := env.DialBluetooth(ctx, p.Bluetooth, "", true); err != nil {
				logger.Warn("bluetooth: manual connect failed",
					log.String("address", p.Bluetooth),
					log.Error(err))
				return ipc.Response{OK: false, Error: err.Error()}
			}
			// The Bluetooth handshake is synchronous, so report which device
			// answered. This lets `kcd pair --bluetooth` pair without a
			// second lookup or asking the user to run `kcd devices`.
			var result ipc.ConnectResult
			for _, dev := range devices.List() {
				if dev.UsesBluetooth() && strings.EqualFold(dev.BluetoothAddress(), p.Bluetooth) {
					result.DeviceID = dev.ID()
					break
				}
			}
			data, err := json.Marshal(result)
			if err != nil {
				return ipc.Response{OK: false, Error: "encode connect result"}
			}
			return ipc.Response{OK: true, Data: data}
		}

		addr := net.ParseIP(p.IP)
		if addr == nil {
			return ipc.Response{OK: false, Error: "invalid IP address"}
		}

		go func() {
			// No target ID: the peer is whoever answers here. Empty omits
			// targetDeviceId; stock peers drop misaddressed identities.
			env.Dial(ctx, addr, env.cfg.TCPPort, "", protocol.ProtocolVersion, true)
		}()

		return ipc.Response{OK: true}
	})

	handler.Register(ipc.CmdBroadcastStart, func(req ipc.Request) ipc.Response {
		bc.Start(ctx)
		return ipc.Response{OK: true}
	})
	handler.Register(ipc.CmdBroadcastStop, func(req ipc.Request) ipc.Response {
		bc.Stop()
		// Pairing window closed: drop discovery connections that never paired
		// so strangers don't linger; pairs, in-flight requests, intents stay.
		for _, dev := range devices.List() {
			if !dev.IsConnected() || dev.State() != device.StateUnpaired || dev.PairDialActive() {
				continue
			}
			logger.Debug("broadcast stopped, dropping unpaired discovery connection",
				log.String("device_id", dev.ID()))
			dev.Disconnect()
		}
		return ipc.Response{OK: true}
	})

	handler.Register(ipc.CmdStatus, func(req ipc.Request) ipc.Response {
		uptime := time.Since(startedAt)
		h := int(uptime.Hours())
		m := int(uptime.Minutes()) % 60
		uptimeHuman := fmt.Sprintf("%dh %dm", h, m)

		pluginNames := make([]string, 0)
		for _, p := range plugins.All() {
			pluginNames = append(pluginNames, p.Name())
		}

		total := 0
		connected := 0
		devInfos := make([]ipc.StatusDevice, 0)
		for _, d := range devices.List() {
			total++
			isConnected := d.IsConnected()
			if isConnected {
				connected++
			}
			info := ipc.StatusDevice{
				ID:               d.ID(),
				Name:             d.Name(),
				Type:             d.Type(),
				State:            d.State().String(),
				Connected:        isConnected,
				Transport:        string(d.TransportKind()),
				BluetoothAddress: d.BluetoothAddress(),
			}
			if d.UsesBluetooth() {
				info.Addr = "bt:" + d.BluetoothAddress()
			} else if ip := d.RemoteIP(); ip != nil && isConnected {
				info.Addr = ip.String()
				if port := d.LastPort(); port > 0 {
					info.Addr += fmt.Sprintf(":%d", port)
				}
			} else if ip := d.LastIP(); ip != nil {
				info.Addr = ip.String()
			}
			if charge, charging := d.GetBattery(); d.HasBattery() {
				info.Battery = &ipc.StatusBattery{
					Charge:   charge,
					Charging: charging,
					AgeMs:    d.BatteryAge().Milliseconds(),
				}
			}
			if lastSeen := d.LastSeen(); !lastSeen.IsZero() {
				info.LastSeen = lastSeen.UTC().Format(time.RFC3339)
			}
			devInfos = append(devInfos, info)
		}

		data, _ := json.Marshal(ipc.StatusResponse{
			Version:        Version,
			StartedAt:      startedAt.UTC().Format(time.RFC3339),
			UptimeHuman:    uptimeHuman,
			SocketPath:     cfg.SocketPath,
			ConfigPath:     cfg.ConfigPath,
			TCPPort:        cfg.TCPPort,
			Plugins:        pluginNames,
			DeviceCount:    total,
			ConnectedCount: connected,
			Devices:        devInfos,
		})
		return ipc.Response{OK: true, Data: data}
	})

	handler.Register(ipc.CmdMprisStatus, func(req ipc.Request) ipc.Response {
		pl, ok := plugin.Lookup[*mpris.MPRISPlugin](plugins)
		if !ok {
			return ipc.Response{OK: false, Error: "mpris plugin not enabled"}
		}
		status := pl.DebugStatus()
		return jsonOK(status)
	})
}

// configAPIKeys is the single source for config_get values and the
// config_schema listing, so the two can never drift apart.
type configAPIKey struct {
	key   string
	typ   string
	enum  []string
	live  bool
	value func(*config.Config) any
}

var configAPIKeys = []configAPIKey{
	{"log_level", "string", nil, true, func(c *config.Config) any { return c.LogLevel }},
	{"device_name", "string", nil, false, func(c *config.Config) any { return c.DeviceName }},
	{"device_type", "string", nil, false, func(c *config.Config) any { return c.DeviceType }},
	{"share.accept", "string", []string{"always", "auto", "never"}, false, func(c *config.Config) any { return c.Share.Accept }},
	{"share.text_action", "string", nil, false, func(c *config.Config) any { return c.Share.TextAction }},
	{"share.url_action", "string", nil, false, func(c *config.Config) any { return c.Share.URLAction }},
	{"clipboard.receive", "bool", nil, false, func(c *config.Config) any { return c.Clipboard.Receive }},
	{"clipboard.send", "bool", nil, false, func(c *config.Config) any { return c.Clipboard.Send }},
	{"ipc.readonly_socket", "string", nil, false, func(c *config.Config) any { return c.IPC.ReadOnlySocket }},
	{"runcommand.default_timeout", "string", nil, false, func(c *config.Config) any {
		return time.Duration(c.RunCommand.DefaultTimeout).String()
	}},
}

func configAPIValues(cfg *config.Config) map[string]any {
	values := make(map[string]any, len(configAPIKeys))
	for _, entry := range configAPIKeys {
		values[entry.key] = entry.value(cfg)
	}
	return values
}

// configAPIValuesForEnv fills configAPIKeys for an env, substituting the
// live log level for the startup config value: SIGHUP reload applies a new
// level to the logger and records it atomically (the config struct is not
// safe to mutate while handlers read it).
func configAPIValuesForEnv(env *transportEnv) map[string]any {
	values := configAPIValues(env.cfg)
	values["log_level"] = env.currentLogLevel()
	return values
}

func configAPISchema() []map[string]any {
	schema := make([]map[string]any, 0, len(configAPIKeys))
	for _, entry := range configAPIKeys {
		row := map[string]any{"key": entry.key, "type": entry.typ, "live": entry.live}
		if entry.enum != nil {
			row["enum"] = entry.enum
		}
		schema = append(schema, row)
	}
	return schema
}
