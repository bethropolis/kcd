package daemon

import (
	"context"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/sftp"
)

// sftpUnmountRequestBudget bounds the IPC response, not the release itself.
// The release keeps running so a busy mount is still cleaned up; the caller
// must be told promptly when the filesystem is wedged.
const sftpUnmountRequestBudget = 15 * time.Second

// readOnlyFor resolves a per-request override against the default; the field
// is a pointer so absent never flips a read-only default back to writable.
func readOnlyFor(pl *sftp.SftpPlugin, override *bool) bool {
	if override != nil {
		return *override
	}
	return pl.ReadOnlyByDefault()
}

func registerSftpRoutes(handler *ipc.Handler, devices *device.Registry, plugins *plugin.Registry) {
	handler.Register(ipc.CmdSftpInfo, func(req ipc.Request) ipc.Response {
		var p ipc.SftpInfoPayload
		return pluginRoute(req, &p, plugins, "SFTP", func(sftpPl *sftp.SftpPlugin) ipc.Response {
			info := sftpPl.Info(p.DeviceID, p.ShowPassword)
			if info == nil {
				return ipc.Response{OK: false, Error: "no SFTP credentials cached for this device — use 'kcd sftp request' first"}
			}
			return jsonOK(info)
		})
	})
	handler.Register(ipc.CmdSftpVolumes, func(req ipc.Request) ipc.Response {
		var p ipc.DevicePayload
		return pluginRoute(req, &p, plugins, "SFTP", func(sftpPl *sftp.SftpPlugin) ipc.Response {
			volumes := sftpPl.Volumes(p.DeviceID)
			if volumes == nil {
				return ipc.Response{OK: false, Error: "no volumes available — use 'kcd sftp request' first"}
			}
			return jsonOK(volumes)
		})
	})
	handler.Register(ipc.CmdSftpMount, func(req ipc.Request) ipc.Response {
		var p ipc.SftpMountPayload
		return deviceRoute(req, &p, devices, plugins, "SFTP", func(dev *device.Device, sftpPl *sftp.SftpPlugin) ipc.Response {
			if err := sftpPl.RequestMount(dev); err != nil {
				return ipc.Response{OK: false, Error: err.Error()}
			}
			return ipc.Response{OK: true}
		})
	})
	handler.Register(ipc.CmdSftpMountLocal, func(req ipc.Request) ipc.Response {
		var p ipc.SftpMountPayload
		return deviceRoute(req, &p, devices, plugins, "SFTP", func(dev *device.Device, sftpPl *sftp.SftpPlugin) ipc.Response {
			browsePath, err := sftpPl.RequestAndMount(context.Background(), dev, readOnlyFor(sftpPl, p.ReadOnly))
			if err != nil {
				return ipc.Response{OK: false, Error: err.Error()}
			}
			return jsonOK(map[string]string{"path": browsePath})
		})
	})
	handler.Register(ipc.CmdSftpUnmount, func(req ipc.Request) ipc.Response {
		var p ipc.DevicePayload
		return pluginRoute(req, &p, plugins, "SFTP", func(sftpPl *sftp.SftpPlugin) ipc.Response {
			ctx, cancel := context.WithTimeout(context.Background(), sftpUnmountRequestBudget)
			defer cancel()
			if err := sftpPl.UnmountContext(ctx, p.DeviceID); err != nil {
				return ipc.Response{OK: false, Error: err.Error()}
			}
			return ipc.Response{OK: true}
		})
	})
	handler.Register(ipc.CmdSftpBrowse, func(req ipc.Request) ipc.Response {
		var p ipc.SftpBrowsePayload
		return deviceRoute(req, &p, devices, plugins, "SFTP", func(dev *device.Device, sftpPl *sftp.SftpPlugin) ipc.Response {

			// Index/name resolution happens in RequestAndMountVolume
			// against the just-fetched credentials; the cache is empty
			// on a fresh connection.
			volumePath := p.Volume

			mountPath, volumes, err := sftpPl.RequestAndMountVolume(context.Background(), dev, volumePath, readOnlyFor(sftpPl, p.ReadOnly))
			if err != nil {
				return ipc.Response{OK: false, Error: err.Error()}
			}

			vols := make([]ipc.StorageVolumeResponse, len(volumes))
			for i, v := range volumes {
				vols[i] = ipc.StorageVolumeResponse{Name: v.Name, Path: v.Path}
			}

			return jsonOK(ipc.SftpBrowseResponse{
				Path:    mountPath,
				Volumes: vols,
			})
		})
	})
}
