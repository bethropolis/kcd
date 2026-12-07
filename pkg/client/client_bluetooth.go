package client

import (
	"encoding/json"
	"fmt"

	"github.com/bethropolis/kcd/internal/ipc"
)

// BluetoothStatus returns the daemon-owned Bluetooth transport snapshot,
// including OS-bonded devices. A disabled or unavailable transport is reported
// in the response instead of as an error.
func (c *Client) BluetoothStatus() (*ipc.BluetoothStatusResponse, error) {
	res, err := c.Call(ipc.CmdBluetoothStatus, nil)
	if err != nil {
		return nil, err
	}
	var status ipc.BluetoothStatusResponse
	if err := json.Unmarshal(res.Data, &status); err != nil {
		return nil, fmt.Errorf("decode bluetooth status response: %w", err)
	}
	return &status, nil
}
