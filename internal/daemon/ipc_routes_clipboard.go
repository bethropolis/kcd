package daemon

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/clipboard"
	"github.com/bethropolis/kcd/internal/plugins/share"
)

func registerClipboardRoutes(handler *ipc.Handler, devices *device.Registry, plugins *plugin.Registry) {
	handler.Register(ipc.CmdClipboardPush, func(req ipc.Request) ipc.Response {
		var p ipc.DevicePayload
		return deviceRoute(req, &p, devices, plugins, "Clipboard", func(dev *device.Device, clipPl *clipboard.ClipboardPlugin) ipc.Response {
			return pushClipboard(dev, clipPl, plugins)
		})
	})
}

// pushClipboard sends local clipboard text, or the clipboard image as a
// file when the clipboard holds an image instead. Type detection runs
// first: reading text from an image-only clipboard errors on Linux tools
// and would invalidate the backend before any fallback could run.
func pushClipboard(dev *device.Device, clipPl *clipboard.ClipboardPlugin, plugins *plugin.Registry) ipc.Response {
	ctx := context.Background()
	hasText, err := clipPl.HasText(ctx)
	if err != nil {
		return ipc.Response{OK: false, Error: "clipboard push failed: " + err.Error()}
	}
	if hasText {
		if err := clipboard.Push(ctx, dev, clipPl); err != nil {
			return ipc.Response{OK: false, Error: "clipboard push failed: " + err.Error()}
		}
		return jsonOK(ipc.ClipboardPushResponse{Kind: "text", DeviceID: dev.ID(), DeviceName: dev.Name()})
	}

	path, cleanup, _, err := clipPl.ReadImage(ctx)
	if err != nil {
		if errors.Is(err, clipboard.ErrNoImage) {
			return jsonOK(ipc.ClipboardPushResponse{Kind: "none", DeviceID: dev.ID(), DeviceName: dev.Name()})
		}
		if errors.Is(err, clipboard.ErrSendingDisabled) {
			return ipc.Response{OK: false, Error: "clipboard push failed: " + err.Error()}
		}
		return ipc.Response{OK: false, Error: "clipboard push failed: " + err.Error()}
	}
	sharePl, ok := clipboardSharePlugin(plugins)
	if !ok {
		cleanup()
		return ipc.Err(ipc.CodePluginDisabled, "share plugin disabled", map[string]string{"plugin": "Share"})
	}
	// The image leaves as a share transfer, so the per-device Share
	// policy applies exactly as it does on the share route itself.
	if !plugins.DevicePluginEnabled(dev.ID(), "Share") {
		cleanup()
		return ipc.Err(ipc.CodePluginDisabledDevice, "plugin disabled for device",
			map[string]string{"deviceId": dev.ID(), "plugin": "Share"})
	}
	// SendFile removes the temp file from its completion hook; on the
	// synchronous error paths that hook fires before SendFile returns.
	if err := sharePl.SendFile(ctx, dev, path, share.WithOnDone(cleanup)); err != nil {
		return ipc.Response{OK: false, Error: "clipboard push failed: " + err.Error()}
	}
	return jsonOK(ipc.ClipboardPushResponse{Kind: "image", File: filepath.Base(path), DeviceID: dev.ID(), DeviceName: dev.Name()})
}

func clipboardSharePlugin(plugins *plugin.Registry) (*share.SharePlugin, bool) {
	p, ok := plugins.GetByName("Share")
	if !ok {
		return nil, false
	}
	typed, ok := p.(*share.SharePlugin)
	return typed, ok
}
