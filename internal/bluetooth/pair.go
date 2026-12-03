package bluetooth

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	agentInterface        = "org.bluez.Agent1"
	agentManagerInterface = "org.bluez.AgentManager1"
	agentManagerPath      = dbus.ObjectPath("/org/bluez")
)

// PairPrompter handles the interactive questions BlueZ asks while bonding.
// Implementations must be safe for calls from the D-Bus dispatch goroutine.
type PairPrompter interface {
	Confirm(deviceName string, passkey uint32) (bool, error)
	RequestPIN(deviceName string) (string, error)
	RequestPasskey(deviceName string) (uint32, error)
	Notify(message string)
}

// PairResult describes a successful OS-level Bluetooth bond.
type PairResult struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
	Trusted bool   `json:"trusted"`
}

// Pair bonds with a BlueZ device. It registers a temporary Agent1 for the
// duration of the operation so passkey and confirmation prompts never fall
// back to an unattended agent. The daemon deliberately does not do this:
// pairing must be an explicit user action.
func Pair(ctx context.Context, adapter, address string, trust bool, prompter PairPrompter) (*PairResult, error) {
	if prompter == nil {
		return nil, fmt.Errorf("bluetooth: pairing needs an interactive prompter")
	}
	address, err := NormalizeAddress(address)
	if err != nil {
		return nil, err
	}
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, fmt.Errorf("bluetooth: system bus: %w", err)
	}
	path, err := findDevicePath(ctx, bus, adapter, address)
	if err != nil {
		return nil, err
	}
	name := deviceName(ctx, bus, path)
	if name == "" {
		name = address
	}

	agent := &pairAgent{name: name, prompter: prompter}
	agentPath := dbus.ObjectPath(fmt.Sprintf("/org/kcd/Agent1/%d", os.Getpid()))
	if err := bus.Export(agent, agentPath, agentInterface); err != nil {
		return nil, fmt.Errorf("bluetooth: export pairing agent: %w", err)
	}
	defer func() {
		_ = bus.Export(nil, agentPath, agentInterface)
	}()

	manager := bus.Object(bluezService, agentManagerPath)
	call := manager.CallWithContext(ctx, agentManagerInterface+".RegisterAgent", 0, agentPath, "KeyboardDisplay")
	if call.Err != nil {
		return nil, fmt.Errorf("bluetooth: register pairing agent: %w", call.Err)
	}
	defer unregisterAgent(bus, agentPath)

	obj := bus.Object(bluezService, path)
	if call := obj.CallWithContext(ctx, deviceInterface+".Pair", 0); call.Err != nil && !isDBusError(call.Err, "org.bluez.Error.AlreadyExists") {
		return nil, fmt.Errorf("bluetooth: pair %s: %w (try bluetoothctl pair %s if the system agent is required)",
			address, call.Err, address)
	}

	trusted := false
	if trust {
		value := dbus.MakeVariant(true)
		call := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", 0, deviceInterface, "Trusted", value)
		if call.Err != nil {
			return nil, fmt.Errorf("bluetooth: paired with %s but could not set Trusted: %w", address, call.Err)
		}
		trusted = true
	}
	return &PairResult{Address: address, Name: name, Trusted: trusted}, nil
}

func unregisterAgent(bus *dbus.Conn, path dbus.ObjectPath) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = bus.Object(bluezService, agentManagerPath).
		CallWithContext(ctx, agentManagerInterface+".UnregisterAgent", 0, path).Err
}

// findDevicePath resolves a BlueZ Device1 object by address, optionally
// restricting the search to one adapter.
func findDevicePath(ctx context.Context, bus *dbus.Conn, adapter, address string) (dbus.ObjectPath, error) {
	address, err := NormalizeAddress(address)
	if err != nil {
		return "", err
	}
	objects, err := managedObjects(ctx, bus)
	if err != nil {
		return "", err
	}
	prefix := ""
	if strings.TrimSpace(adapter) != "" {
		prefix = "/org/bluez/" + strings.TrimSpace(adapter)
		if strings.HasPrefix(strings.TrimSpace(adapter), "/") {
			prefix = strings.TrimSpace(adapter)
		}
	}
	for path, ifaces := range objects {
		props := ifaces[deviceInterface]
		if props == nil {
			continue
		}
		if prefix != "" && !strings.HasPrefix(string(path), prefix+"/") {
			continue
		}
		got, ok := stringProperty(props, "Address")
		if !ok {
			continue
		}
		if strings.EqualFold(got, address) {
			return path, nil
		}
	}
	return "", fmt.Errorf("bluetooth: device %s is not known to BlueZ; run `kcd bluetooth scan` or pair it with bluetoothctl first", address)
}

func deviceName(ctx context.Context, bus *dbus.Conn, path dbus.ObjectPath) string {
	obj := bus.Object(bluezService, path)
	for _, property := range []string{"Alias", "Name"} {
		var value dbus.Variant
		call := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, deviceInterface, property)
		if call.Err != nil {
			continue
		}
		if err := call.Store(&value); err != nil {
			continue
		}
		if name, ok := value.Value().(string); ok && name != "" {
			return name
		}
	}
	return ""
}

type pairAgent struct {
	name     string
	prompter PairPrompter
}

// Release is called when BlueZ unregisters the agent.
func (a *pairAgent) Release() {}

// RequestPinCode asks the user for a legacy PIN.
func (a *pairAgent) RequestPinCode(_ dbus.ObjectPath) (string, *dbus.Error) {
	value, err := a.prompter.RequestPIN(a.name)
	if err != nil {
		return "", agentError("org.bluez.Error.Rejected", err)
	}
	if strings.TrimSpace(value) == "" {
		return "", agentError("org.bluez.Error.Rejected", fmt.Errorf("empty PIN"))
	}
	return value, nil
}

// DisplayPinCode reports a PIN generated by the peer.
func (a *pairAgent) DisplayPinCode(_ dbus.ObjectPath, pin string) *dbus.Error {
	a.prompter.Notify(fmt.Sprintf("Bluetooth PIN for %s: %s", a.name, pin))
	return nil
}

// RequestPasskey asks the user for a numeric passkey.
func (a *pairAgent) RequestPasskey(_ dbus.ObjectPath) (uint32, *dbus.Error) {
	value, err := a.prompter.RequestPasskey(a.name)
	if err != nil {
		return 0, agentError("org.bluez.Error.Rejected", err)
	}
	return value, nil
}

// DisplayPasskey reports a passkey generated by the peer.
func (a *pairAgent) DisplayPasskey(_ dbus.ObjectPath, passkey uint32, entered uint16) *dbus.Error {
	if entered == 0 {
		a.prompter.Notify(fmt.Sprintf("Bluetooth passkey for %s: %06d", a.name, passkey))
	}
	return nil
}

// RequestConfirmation asks the user to compare a passkey.
func (a *pairAgent) RequestConfirmation(_ dbus.ObjectPath, passkey uint32) *dbus.Error {
	ok, err := a.prompter.Confirm(a.name, passkey)
	if err != nil {
		return agentError("org.bluez.Error.Rejected", err)
	}
	if !ok {
		return agentError("org.bluez.Error.Rejected", fmt.Errorf("pairing rejected"))
	}
	return nil
}

// RequestAuthorization asks the user to allow a device to connect.
func (a *pairAgent) RequestAuthorization(_ dbus.ObjectPath) *dbus.Error {
	ok, err := a.prompter.Confirm(a.name, 0)
	if err != nil {
		return agentError("org.bluez.Error.Rejected", err)
	}
	if !ok {
		return agentError("org.bluez.Error.Rejected", fmt.Errorf("pairing rejected"))
	}
	return nil
}

// AuthorizeService asks the user to allow one service on a device.
func (a *pairAgent) AuthorizeService(_ dbus.ObjectPath, uuid string) *dbus.Error {
	ok, err := a.prompter.Confirm(a.name, 0)
	if err != nil {
		return agentError("org.bluez.Error.Rejected", err)
	}
	if !ok {
		return agentError("org.bluez.Error.Rejected", fmt.Errorf("service %s rejected", uuid))
	}
	return nil
}

// Cancel is called when BlueZ aborts the pairing attempt.
func (a *pairAgent) Cancel() {
	a.prompter.Notify("Bluetooth pairing cancelled")
}

func agentError(name string, err error) *dbus.Error {
	return dbus.NewError(name, []any{err.Error()})
}

// ParsePasskey parses the numeric passkey entered by the user.
func ParsePasskey(value string) (uint32, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, fmt.Errorf("empty passkey")
	}
	parsed, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid passkey")
	}
	return uint32(parsed), nil
}
