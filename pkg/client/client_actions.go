package client

import (
	"encoding/json"

	"github.com/bethropolis/kcd/internal/ipc"
)

// Ping sends a ping packet to a specific device.
func (c *Client) Ping(deviceID string) error {
	_, err := c.Call(ipc.CmdPing, ipc.DevicePayload{DeviceID: deviceID})
	return err
}

// Battery queries the daemon for a device's battery state.
func (c *Client) Battery(deviceID string) (int, bool, error) {
	res, err := c.Call(ipc.CmdBattery, ipc.DevicePayload{DeviceID: deviceID})
	if err != nil {
		return 0, false, err
	}

	var data struct {
		Charge   int  `json:"charge"`
		Charging bool `json:"charging"`
	}
	if err := json.Unmarshal(res.Data, &data); err != nil {
		return 0, false, err
	}
	return data.Charge, data.Charging, nil
}

// ClipboardPush triggers an outgoing clipboard sync from desktop to device.
func (c *Client) ClipboardPush(deviceID string) error {
	_, err := c.ClipboardPushResult(deviceID)
	return err
}

// ClipboardPushResult is ClipboardPush plus the outcome detail: for an
// image push, Kind is "image" and File is the sent file's base name; for
// an empty clipboard, Kind is "none" and nothing was sent; for text the
// daemon reports Kind "text", but an old daemon may omit data entirely,
// in which case Kind defaults to "text" (old-daemon compat). Current
// daemons also populate DeviceID and DeviceName with the recipient.
func (c *Client) ClipboardPushResult(deviceID string) (ipc.ClipboardPushResponse, error) {
	resp, err := c.Call(ipc.CmdClipboardPush, ipc.DevicePayload{DeviceID: deviceID})
	if err != nil {
		return ipc.ClipboardPushResponse{}, err
	}
	var result ipc.ClipboardPushResponse
	if len(resp.Data) > 0 {
		if err := json.Unmarshal(resp.Data, &result); err != nil {
			return ipc.ClipboardPushResponse{}, err
		}
	} else {
		result.Kind = "text"
	}
	return result, nil
}

// RemoteCommand is one executable command advertised by a remote device.
type RemoteCommand struct {
	Name    string `json:"name"`
	Command string `json:"command"`
}

// RunList returns the remote command list, blocking until the device replies
// (the daemon holds the request open) or the call times out.
func (c *Client) RunList(deviceID string) ([]RemoteCommand, error) {
	resp, err := c.Call(ipc.CmdRunList, ipc.DevicePayload{DeviceID: deviceID})
	if err != nil {
		return nil, err
	}
	var commands []RemoteCommand
	if len(resp.Data) > 0 {
		_ = json.Unmarshal(resp.Data, &commands)
	}
	return commands, nil
}

// RunExec requests the remote device to execute a specific command key.
func (c *Client) RunExec(deviceID string, key string) error {
	_, err := c.Call(ipc.CmdRunExec, ipc.DevicePayload{DeviceID: deviceID, Key: key})
	return err
}

// ShareFile requests the daemon to send a local file to the remote device.
func (c *Client) ShareFile(deviceID string, filePath string) error {
	_, err := c.Call(ipc.CmdShare, ipc.SharePayload{DeviceID: deviceID, FilePath: filePath})
	return err
}

// NotifyReply requests the daemon to send a reply to an Android notification.
func (c *Client) NotifyReply(deviceID, replyID, message string) error {
	_, err := c.Call(ipc.CmdNotifyReply, ipc.NotifyReplyPayload{
		DeviceID: deviceID,
		ReplyID:  replyID,
		Message:  message,
	})
	return err
}

// NotifyDismiss requests the daemon to clear a notification on the remote device.
func (c *Client) NotifyDismiss(deviceID, notificationID string) error {
	_, err := c.Call(ipc.CmdNotifyDismiss, ipc.NotifyDismissPayload{
		DeviceID:       deviceID,
		NotificationID: notificationID,
	})
	return err
}

// NotifyAction requests the daemon to trigger a notification action on the remote device.
func (c *Client) NotifyAction(deviceID, notificationID, action string) error {
	_, err := c.Call(ipc.CmdNotifyAction, ipc.NotifyActionPayload{
		DeviceID:       deviceID,
		NotificationID: notificationID,
		Action:         action,
	})
	return err
}

// CallMute requests the daemon to mute an incoming call on the remote device.
func (c *Client) CallMute(deviceID string) error {
	_, err := c.Call(ipc.CmdCallMute, ipc.DevicePayload{DeviceID: deviceID})
	return err
}

// FindMyPhone requests the remote device to ring loudly.
func (c *Client) FindMyPhone(deviceID string) error {
	_, err := c.Call(ipc.CmdFindMyPhone, ipc.DevicePayload{DeviceID: deviceID})
	return err
}

// Lock requests the daemon to lock the session.
func (c *Client) Lock(deviceID string) error {
	_, err := c.Call(ipc.CmdLock, ipc.DevicePayload{DeviceID: deviceID})
	return err
}

// Unlock requests the daemon to unlock the session.
func (c *Client) Unlock(deviceID string) error {
	_, err := c.Call(ipc.CmdUnlock, ipc.DevicePayload{DeviceID: deviceID})
	return err
}
