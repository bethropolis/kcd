package bluetooth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func deviceProperties(address, alias string) map[string]dbus.Variant {
	return map[string]dbus.Variant{
		"Address":          dbus.MakeVariant(address),
		"Alias":            dbus.MakeVariant(alias),
		"Paired":           dbus.MakeVariant(true),
		"Trusted":          dbus.MakeVariant(true),
		"Connected":        dbus.MakeVariant(false),
		"RSSI":             dbus.MakeVariant(int16(-42)),
		"ServicesResolved": dbus.MakeVariant(true),
		"UUIDs":            dbus.MakeVariant([]string{"00001101-0000-1000-8000-00805f9b34fb", strings.ToUpper(ServiceUUID)}),
	}
}

func TestDeviceFromProperties(t *testing.T) {
	device, ok := deviceFromProperties(deviceProperties("aa:bb:cc:dd:ee:ff", "Pixel 8 Pro"))
	if !ok {
		t.Fatal("device rejected")
	}
	if device.Address != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("address = %q", device.Address)
	}
	if device.Name != "Pixel 8 Pro" {
		t.Fatalf("name = %q", device.Name)
	}
	if !device.Paired || !device.Trusted || device.Connected {
		t.Fatalf("unexpected state: %+v", device)
	}
	if device.RSSI == nil || *device.RSSI != -42 {
		t.Fatalf("rssi = %v", device.RSSI)
	}
	if !device.KCDCapable {
		t.Fatal("expected KCD capability from UUID")
	}
}

func TestDeviceFromPropertiesFallsBackToAddress(t *testing.T) {
	props := map[string]dbus.Variant{"Address": dbus.MakeVariant("11:22:33:44:55:66")}
	device, ok := deviceFromProperties(props)
	if !ok {
		t.Fatal("device rejected")
	}
	if device.Name != device.Address {
		t.Fatalf("name = %q, address = %q", device.Name, device.Address)
	}
	if device.KCDCapable {
		t.Fatal("device without UUIDs is not KCD capable")
	}
}

func TestHasServiceUUID(t *testing.T) {
	for _, uuid := range []string{
		ServiceUUID,
		strings.ToUpper(ServiceUUID),
		strings.ReplaceAll(ServiceUUID, "-", ""),
		"{" + ServiceUUID + "}",
	} {
		if !hasServiceUUID([]string{uuid}) {
			t.Fatalf("expected %q to match", uuid)
		}
	}
	if hasServiceUUID([]string{"00001101-0000-1000-8000-00805f9b34fb"}) {
		t.Fatal("unexpected KCD UUID match")
	}
}

func TestSortDevicesIsNameThenAddress(t *testing.T) {
	devices := map[string]DiscoveredDevice{
		"2": {Address: "22:22:22:22:22:22", Name: "beta"},
		"1": {Address: "11:11:11:11:11:11", Name: "Alpha"},
		"3": {Address: "33:33:33:33:33:33", Name: "Alpha"},
	}
	sorted := sortDevices(devices)
	if len(sorted) != 3 {
		t.Fatalf("len = %d", len(sorted))
	}
	if sorted[0].Address != "11:11:11:11:11:11" || sorted[1].Address != "33:33:33:33:33:33" || sorted[2].Address != "22:22:22:22:22:22" {
		t.Fatalf("unexpected order: %+v", sorted)
	}
}

func TestParsePasskey(t *testing.T) {
	if got, err := ParsePasskey("123456"); err != nil || got != 123456 {
		t.Fatalf("ParsePasskey = %d, %v", got, err)
	}
	for _, value := range []string{"", "abc", "-1", "4294967296"} {
		if _, err := ParsePasskey(value); err == nil {
			t.Fatalf("expected %q to fail", value)
		}
	}
}

type fakePrompter struct {
	confirm bool
	err     error
	notify  string
}

func (p *fakePrompter) Confirm(string, uint32) (bool, error)  { return p.confirm, p.err }
func (p *fakePrompter) RequestPIN(string) (string, error)     { return "1234", p.err }
func (p *fakePrompter) RequestPasskey(string) (uint32, error) { return 123456, p.err }
func (p *fakePrompter) Notify(message string)                 { p.notify = message }

func TestPairAgentConfirmation(t *testing.T) {
	agent := &pairAgent{name: "Pixel", prompter: &fakePrompter{confirm: true}}
	if err := agent.RequestConfirmation("", 123456); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	rejecting := &pairAgent{name: "Pixel", prompter: &fakePrompter{confirm: false}}
	err := rejecting.RequestConfirmation("", 123456)
	if err == nil || err.Name != "org.bluez.Error.Rejected" {
		t.Fatalf("rejection = %v", err)
	}
}

func TestPairAgentPINAndPasskey(t *testing.T) {
	agent := &pairAgent{name: "Pixel", prompter: &fakePrompter{}}
	if pin, err := agent.RequestPinCode(""); err != nil || pin != "1234" {
		t.Fatalf("PIN = %q, %v", pin, err)
	}
	if passkey, err := agent.RequestPasskey(""); err != nil || passkey != 123456 {
		t.Fatalf("passkey = %d, %v", passkey, err)
	}
}

func TestIsDBusError(t *testing.T) {
	for _, err := range []error{
		dbus.NewError("org.bluez.Error.InProgress", nil),
		*dbus.NewError("org.bluez.Error.InProgress", nil),
		errors.New("not a dbus error"),
	} {
		if got := isDBusError(err, "org.bluez.Error.InProgress"); got != (err.Error() == "org.bluez.Error.InProgress") {
			t.Fatalf("isDBusError(%T) = %v", err, got)
		}
	}
}

func TestScanRejectsNonPositiveTimeout(t *testing.T) {
	if _, err := Scan(t.Context(), "", 0); err == nil {
		t.Fatal("expected zero timeout to fail")
	}
	if _, err := Scan(t.Context(), "", -time.Second); err == nil {
		t.Fatal("expected negative timeout to fail")
	}
}
