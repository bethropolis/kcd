package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/mpris"
)

const mprisRefreshTimeout = 1500 * time.Millisecond

func registerMprisRoutes(handler *ipc.Handler, devices *device.Registry, plugins *plugin.Registry) {
	handler.Register(ipc.CmdMprisAction, func(req ipc.Request) ipc.Response {
		var p ipc.MprisActionPayload
		return pluginRoute(req, &p, plugins, "MPRIS", func(mprisPl *mpris.MPRISPlugin) ipc.Response {

			targetDeviceID := p.DeviceID
			if targetDeviceID == "" {
				devs := devices.List()
				for _, d := range devs {
					if d.IsConnected() && plugins.DevicePluginEnabled(d.ID(), "MPRIS") && mprisPl.RemoteState(d.ID()) != nil {
						targetDeviceID = d.ID()
						break
					}
				}
				if targetDeviceID == "" {
					for _, d := range devs {
						if d.IsConnected() && plugins.DevicePluginEnabled(d.ID(), "MPRIS") {
							targetDeviceID = d.ID()
							break
						}
					}
				}
			}
			if targetDeviceID == "" {
				return ipc.Response{OK: false, Error: "no connected device found"}
			}

			dev, ok := devices.Get(targetDeviceID)
			if !ok {
				return ipc.Response{OK: false, Error: fmt.Sprintf("device %s not found", targetDeviceID)}
			}
			if !plugins.DevicePluginEnabled(dev.ID(), "MPRIS") {
				return ipc.Err(ipc.CodePluginDisabledDevice, "plugin disabled for device",
					map[string]string{"deviceId": dev.ID(), "plugin": "MPRIS"})
			}

			player := p.Player
			if player == "" {
				if state := mprisPl.RemoteState(targetDeviceID); state != nil {
					player = state.Player
				}
			}
			if player == "" {
				return ipc.Response{OK: false, Error: "no player known for this device; specify --player"}
			}

			if err := mprisPl.SendAction(dev, player, p.Action, p.Seek, p.SetPosition, p.Volume); err != nil {
				return ipc.Response{OK: false, Error: err.Error()}
			}
			return ipc.Response{OK: true}
		})
	})

	handler.Register(ipc.CmdMprisRemote, func(req ipc.Request) ipc.Response {
		mprisPl, ok := plugin.Lookup[*mpris.MPRISPlugin](plugins)
		if !ok {
			return ipc.Response{OK: false, Error: "mpris plugin not enabled"}
		}

		// User-initiated query: heal any signal drift first so the
		// listing below reflects current bus truth.
		mprisPl.RequestReconcile()

		// A user query should reflect the current phone state, not just the
		// cache left by the last push. Wait only when a connected device has
		// no cached state; otherwise the background refresh is enough.
		devs := devices.List()
		peers := make([]device.Peer, 0, len(devs))
		for _, d := range devs {
			if plugins.DevicePluginEnabled(d.ID(), "MPRIS") {
				peers = append(peers, d)
			}
		}
		mprisPl.RefreshRemoteStates(context.Background(), peers, mprisRefreshTimeout)

		remoteStates := mprisPl.RemoteStates()
		players := make([]ipc.MprisRemotePlayer, 0)
		for deviceID, state := range remoteStates {
			if state == nil || !plugins.DevicePluginEnabled(deviceID, "MPRIS") {
				continue
			}
			players = append(players, ipc.MprisRemotePlayer{
				DeviceID:       deviceID,
				Player:         state.Player,
				Title:          state.Title,
				Artist:         state.Artist,
				Album:          state.Album,
				AlbumArtUrl:    state.AlbumArtUrl,
				Url:            state.Url,
				Length:         state.Length,
				Pos:            state.Pos,
				IsPlaying:      state.IsPlaying,
				Volume:         state.Volume,
				PlaybackStatus: state.PlaybackStatus,
				CanSeek:        state.CanSeek,
				CanGoNext:      state.CanGoNext,
				CanGoPrevious:  state.CanGoPrevious,
				CanPlay:        state.CanPlay,
				CanPause:       state.CanPause,
				CanControl:     state.CanControl,
				Stale:          state.Stale,
			})
		}

		return jsonOK(ipc.MprisRemoteResponse{Players: players})
	})
}
