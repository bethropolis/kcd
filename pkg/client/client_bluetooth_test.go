package client

import (
	"bufio"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/ipc"
)

func TestBluetoothStatusDecode(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "kcd.sock")
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()

		var request ipc.Request
		if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&request); err != nil {
			serverErr <- err
			return
		}
		if request.Command != ipc.CmdBluetoothStatus || len(request.Payload) != 0 {
			serverErr <- errUnexpectedBluetoothRequest
			return
		}
		response := ipc.Response{OK: true}
		response.Data, _ = json.Marshal(ipc.BluetoothStatusResponse{
			Enabled:       true,
			Available:     true,
			Backend:       "BlueZ",
			PowerOn:       true,
			LastDialError: "timeout",
			Devices: []ipc.BluetoothStatusDevice{{
				Address:   "AA:BB:CC:DD:EE:FF",
				Name:      "Pixel",
				Paired:    true,
				Connected: true,
				LinkOwned: true,
			}},
		})
		serverErr <- json.NewEncoder(conn).Encode(response)
	}()

	client := New(socketPath)
	client.Timeout = time.Second
	status, err := client.BluetoothStatus()
	if err != nil {
		t.Fatal(err)
	}
	if !status.Enabled || !status.Available || !status.PowerOn {
		t.Fatalf("status = %+v, want enabled/available/power-on", status)
	}
	if status.Backend != "BlueZ" || len(status.Devices) != 1 {
		t.Fatalf("status = %+v", status)
	}
	if status.Devices[0].Address != "AA:BB:CC:DD:EE:FF" || !status.Devices[0].Paired {
		t.Fatalf("device = %+v", status.Devices[0])
	}
	if !status.Devices[0].LinkOwned || status.LastDialError != "timeout" {
		t.Fatalf("optional dial fields lost: device=%+v lastDialError=%q", status.Devices[0], status.LastDialError)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

var errUnexpectedBluetoothRequest = errorString("unexpected bluetooth_status request")
