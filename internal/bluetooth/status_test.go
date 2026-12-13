package bluetooth

import (
	"context"
	"errors"
	"testing"
)

func TestManagerStatusComposesPlatformState(t *testing.T) {
	reg := &fakeRegistrar{status: Status{
		PowerOn: true,
		Devices: []PairedDevice{
			{Address: "BB:BB:BB:BB:BB:BB", Name: "Tablet", Paired: true},
			{Address: "AA:AA:AA:AA:AA:AA", Name: "Phone", Paired: true, Connected: true},
		},
	}}
	m := newTestManager(reg)
	defer m.Close()
	m.available = true

	status, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Backend != Backend() {
		t.Fatalf("backend = %q, want %q", status.Backend, Backend())
	}
	if !status.Available {
		t.Fatal("status does not report the registered transport")
	}
	if !status.PowerOn {
		t.Fatal("status lost the measured controller power state")
	}
	if len(status.Devices) != 2 {
		t.Fatalf("devices = %d, want 2", len(status.Devices))
	}
	if status.Devices[0].Address != "AA:AA:AA:AA:AA:AA" {
		t.Fatalf("devices are not sorted by address: %+v", status.Devices)
	}
}

func TestManagerPairedDevicesReturnsBondedList(t *testing.T) {
	reg := &fakeRegistrar{status: Status{
		PowerOn: true,
		Devices: []PairedDevice{{Address: "AA:AA:AA:AA:AA:AA", Name: "Phone", Paired: true}},
	}}
	m := newTestManager(reg)
	defer m.Close()

	devices, err := m.PairedDevices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Address != "AA:AA:AA:AA:AA:AA" {
		t.Fatalf("devices = %+v, want the bonded phone", devices)
	}
}

func TestManagerStatusPropagatesPlatformError(t *testing.T) {
	platformErr := errors.New("radio query failed")
	reg := &fakeRegistrar{statusErr: platformErr}
	m := newTestManager(reg)
	defer m.Close()

	status, err := m.Status(context.Background())
	if !errors.Is(err, platformErr) {
		t.Fatalf("error = %v, want the platform error", err)
	}
	if status.Backend != Backend() {
		t.Fatalf("backend = %q, want %q even on error", status.Backend, Backend())
	}
}

func TestManagerStatusAfterClose(t *testing.T) {
	m := newTestManager(&fakeRegistrar{})
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Status(context.Background()); err == nil {
		t.Fatal("Status succeeded after Close")
	}
	if _, err := m.PairedDevices(context.Background()); err == nil {
		t.Fatal("PairedDevices succeeded after Close")
	}
}
