//go:build linux

package bluetooth

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestBluezStatusFromManagedObjects(t *testing.T) {
	objects := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		"/org/bluez/hci0": {
			adapterInterface: {"Powered": dbus.MakeVariant(true)},
		},
		"/org/bluez/hci1": {
			adapterInterface: {"Powered": dbus.MakeVariant(false)},
		},
		"/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF": {
			deviceInterface: {
				"Address":   dbus.MakeVariant("AA:BB:CC:DD:EE:FF"),
				"Alias":     dbus.MakeVariant("Phone"),
				"Paired":    dbus.MakeVariant(true),
				"Connected": dbus.MakeVariant(true),
			},
		},
		"/org/bluez/hci0/dev_11_22_33_44_55_66": {
			deviceInterface: {
				"Address": dbus.MakeVariant("11:22:33:44:55:66"),
				"Name":    dbus.MakeVariant("Unbonded"),
				"Paired":  dbus.MakeVariant(false),
			},
		},
		"/org/bluez/hci1/dev_77_88_99_AA_BB_CC": {
			deviceInterface: {
				"Address": dbus.MakeVariant("77:88:99:AA:BB:CC"),
				"Name":    dbus.MakeVariant("Second adapter"),
				"Paired":  dbus.MakeVariant(true),
			},
		},
		"/org/bluez/hci0/dev_bad": {
			deviceInterface: {
				"Address": dbus.MakeVariant("not-a-mac"),
				"Paired":  dbus.MakeVariant(true),
			},
		},
	}

	status := bluezStatus(objects, "hci0")
	if !status.PowerOn {
		t.Fatal("hci0 status reports the adapter off")
	}
	if len(status.Devices) != 1 {
		t.Fatalf("hci0 devices = %+v, want only the paired, valid device", status.Devices)
	}
	device := status.Devices[0]
	if device.Address != "AA:BB:CC:DD:EE:FF" || device.Name != "Phone" || !device.Paired || !device.Connected {
		t.Fatalf("device = %+v, want the paired connected phone", device)
	}

	all := bluezStatus(objects, "")
	if !all.PowerOn {
		t.Fatal("unfiltered status reports no powered adapter")
	}
	if len(all.Devices) != 2 {
		t.Fatalf("unfiltered devices = %+v, want two paired devices", all.Devices)
	}
	if all.Devices[0].Address != "77:88:99:AA:BB:CC" || all.Devices[1].Address != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("unfiltered devices are not sorted: %+v", all.Devices)
	}

	second := bluezStatus(objects, "hci1")
	if second.PowerOn {
		t.Fatal("hci1 status reports a powered-off adapter as on")
	}
	if len(second.Devices) != 1 || second.Devices[0].Address != "77:88:99:AA:BB:CC" {
		t.Fatalf("hci1 devices = %+v, want its paired device only", second.Devices)
	}
}
