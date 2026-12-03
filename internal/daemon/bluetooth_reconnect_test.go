package daemon

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/transport"
)

func TestBluetoothReconnectTargets(t *testing.T) {
	logger := log.NewTest(t)
	path := filepath.Join(t.TempDir(), "devices.json")
	infos := []device.DeviceInfo{
		{
			ID: "bt-offline", Name: "BT Phone", Type: "phone",
			State: device.StatePaired, Transport: string(transport.KindBluetooth),
			BluetoothAddress: "AA:BB:CC:DD:EE:01",
		},
		{
			ID: "bt-unpaired", Name: "BT Unpaired", Type: "phone",
			State: device.StateUnpaired, Transport: string(transport.KindBluetooth),
			BluetoothAddress: "AA:BB:CC:DD:EE:02",
		},
		{
			ID: "lan-offline", Name: "LAN Phone", Type: "phone",
			State: device.StatePaired, Transport: string(transport.KindTCP),
		},
		{
			ID: "bt-no-address", Name: "BT No Address", Type: "phone",
			State: device.StatePaired, Transport: string(transport.KindBluetooth),
		},
	}
	if err := device.SaveDevices(path, infos); err != nil {
		t.Fatal(err)
	}
	reg := device.NewRegistry(nil)
	if err := reg.Load(path, logger); err != nil {
		t.Fatal(err)
	}

	targets := bluetoothReconnectTargets(reg.List())
	if len(targets) != 1 {
		t.Fatalf("targets = %d, want only the paired offline Bluetooth device", len(targets))
	}
	if targets[0].ID() != "bt-offline" {
		t.Errorf("target = %q, want bt-offline", targets[0].ID())
	}
}

func TestStartBluetoothReconnectsWithoutManagerIsNoop(t *testing.T) {
	logger := log.NewTest(t)
	path := filepath.Join(t.TempDir(), "devices.json")
	if err := device.SaveDevices(path, []device.DeviceInfo{{
		ID: "bt-offline", Name: "BT Phone", Type: "phone",
		State: device.StatePaired, Transport: string(transport.KindBluetooth),
		BluetoothAddress: "AA:BB:CC:DD:EE:01",
	}}); err != nil {
		t.Fatal(err)
	}
	reg := device.NewRegistry(nil)
	if err := reg.Load(path, logger); err != nil {
		t.Fatal(err)
	}
	env := &transportEnv{devices: reg, logger: logger}

	// Bluetooth disabled: no manager, so startup must not dial or panic.
	env.StartBluetoothReconnects(context.Background())

	dev, _ := reg.Get("bt-offline")
	if dev.ReconnectAttempt() != 0 {
		t.Errorf("reconnect attempt = %d, want 0", dev.ReconnectAttempt())
	}
}
