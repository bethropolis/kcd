package bluetooth

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// DiscoveredDevice is one BlueZ device observed during a scan.
type DiscoveredDevice struct {
	Address          string   `json:"address"`
	Name             string   `json:"name,omitempty"`
	Paired           bool     `json:"paired"`
	Trusted          bool     `json:"trusted"`
	Connected        bool     `json:"connected"`
	RSSI             *int16   `json:"rssi,omitempty"`
	UUIDs            []string `json:"uuids,omitempty"`
	KCDCapable       bool     `json:"kcd_capable"`
	ServicesResolved bool     `json:"services_resolved"`
}

const discoveryPollInterval = 500 * time.Millisecond

// Scan discovers nearby Bluetooth devices through BlueZ. The default adapter
// is the first powered adapter. A scan always stops discovery it started; if
// another client already owns discovery, its session is left untouched.
func Scan(ctx context.Context, adapter string, timeout time.Duration) ([]DiscoveredDevice, error) {
	if timeout <= 0 {
		return nil, fmt.Errorf("bluetooth: scan timeout must be positive")
	}
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, fmt.Errorf("bluetooth: system bus: %w", err)
	}
	adapterPath, err := findAdapterPath(ctx, bus, adapter)
	if err != nil {
		return nil, err
	}
	adapterObj := bus.Object(bluezService, adapterPath)

	// A UUID filter is unreliable for BR/EDR peers: Android may not expose the
	// KDE Connect service until SDP resolution, and BlueZ applies filters before
	// its own service resolution. Scan broadly and filter locally instead.
	filter := map[string]dbus.Variant{"Transport": dbus.MakeVariant("bredr")}
	_ = adapterObj.CallWithContext(ctx, adapterInterface+".SetDiscoveryFilter", 0, filter).Err

	startCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	call := adapterObj.CallWithContext(startCtx, adapterInterface+".StartDiscovery", 0)
	cancel()
	started := true
	if call.Err != nil {
		if !isDBusError(call.Err, "org.bluez.Error.InProgress") {
			return nil, fmt.Errorf("bluetooth: start discovery: %w", call.Err)
		}
		started = false
	}
	if started {
		defer stopDiscovery(bus, adapterPath)
	}

	results := make(map[string]DiscoveredDevice)
	objects, err := managedObjects(ctx, bus)
	if err != nil {
		return nil, err
	}
	collectDevices(results, objects, adapterPath)

	ticker := time.NewTicker(discoveryPollInterval)
	defer ticker.Stop()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	for {
		select {
		case <-ctx.Done():
			return sortDevices(results), ctx.Err()
		case <-deadline.C:
			return sortDevices(results), nil
		case <-ticker.C:
			objects, err := managedObjects(ctx, bus)
			if err != nil {
				continue
			}
			collectDevices(results, objects, adapterPath)
		}
	}
}

// ScanKCDCapable is Scan followed by a local KDE Connect service filter.
func ScanKCDCapable(ctx context.Context, adapter string, timeout time.Duration) ([]DiscoveredDevice, error) {
	devices, err := Scan(ctx, adapter, timeout)
	if err != nil {
		return nil, err
	}
	filtered := devices[:0]
	for _, device := range devices {
		if device.KCDCapable {
			filtered = append(filtered, device)
		}
	}
	return filtered, nil
}

func stopDiscovery(bus *dbus.Conn, adapterPath dbus.ObjectPath) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = bus.Object(bluezService, adapterPath).
		CallWithContext(ctx, adapterInterface+".StopDiscovery", 0).Err
}

func managedObjects(ctx context.Context, bus *dbus.Conn) (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, error) {
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	call := bus.Object(bluezService, objectManagerPath).
		CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil {
		return nil, fmt.Errorf("bluetooth: list BlueZ objects: %w", call.Err)
	}
	if err := call.Store(&objects); err != nil {
		return nil, fmt.Errorf("bluetooth: decode BlueZ objects: %w", err)
	}
	return objects, nil
}

func findAdapterPath(ctx context.Context, bus *dbus.Conn, adapter string) (dbus.ObjectPath, error) {
	objects, err := managedObjects(ctx, bus)
	if err != nil {
		return "", err
	}
	want := strings.TrimSpace(adapter)
	if want != "" && !strings.HasPrefix(want, "/") {
		want = "/org/bluez/" + want
	}
	for path, ifaces := range objects {
		props := ifaces[adapterInterface]
		if props == nil {
			continue
		}
		if want != "" && string(path) != want {
			continue
		}
		if powered, ok := boolProperty(props, "Powered"); ok && powered {
			return path, nil
		}
	}
	if want != "" {
		return "", fmt.Errorf("bluetooth: adapter %s is missing or powered off", strings.TrimSpace(adapter))
	}
	return "", fmt.Errorf("bluetooth: no powered adapter found")
}

func collectDevices(results map[string]DiscoveredDevice, objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant, adapterPath dbus.ObjectPath) {
	prefix := string(adapterPath) + "/"
	for path, ifaces := range objects {
		if !strings.HasPrefix(string(path), prefix) {
			continue
		}
		device, ok := deviceFromProperties(ifaces[deviceInterface])
		if !ok {
			continue
		}
		results[device.Address] = device
	}
}

func deviceFromProperties(props map[string]dbus.Variant) (DiscoveredDevice, bool) {
	if props == nil {
		return DiscoveredDevice{}, false
	}
	address, ok := stringProperty(props, "Address")
	if !ok {
		return DiscoveredDevice{}, false
	}
	address, err := NormalizeAddress(address)
	if err != nil {
		return DiscoveredDevice{}, false
	}
	name, _ := stringProperty(props, "Alias")
	if name == "" {
		name, _ = stringProperty(props, "Name")
	}
	if name == "" {
		name = address
	}
	device := DiscoveredDevice{
		Address:          address,
		Name:             name,
		Paired:           boolPropertyValue(props, "Paired"),
		Trusted:          boolPropertyValue(props, "Trusted"),
		Connected:        boolPropertyValue(props, "Connected"),
		ServicesResolved: boolPropertyValue(props, "ServicesResolved"),
		UUIDs:            stringSliceProperty(props, "UUIDs"),
	}
	device.KCDCapable = hasServiceUUID(device.UUIDs)
	if rssi, ok := int16Property(props, "RSSI"); ok {
		device.RSSI = &rssi
	}
	return device, true
}

func sortDevices(results map[string]DiscoveredDevice) []DiscoveredDevice {
	devices := make([]DiscoveredDevice, 0, len(results))
	for _, device := range results {
		devices = append(devices, device)
	}
	sort.Slice(devices, func(i, j int) bool {
		left, right := strings.ToLower(devices[i].Name), strings.ToLower(devices[j].Name)
		if left == right {
			return devices[i].Address < devices[j].Address
		}
		return left < right
	})
	return devices
}

func hasServiceUUID(uuids []string) bool {
	want := compactUUID(ServiceUUID)
	for _, uuid := range uuids {
		if compactUUID(uuid) == want {
			return true
		}
	}
	return false
}

func compactUUID(uuid string) string {
	uuid = strings.Trim(strings.TrimSpace(uuid), "{}")
	return strings.ToLower(strings.ReplaceAll(uuid, "-", ""))
}

func boolPropertyValue(props map[string]dbus.Variant, name string) bool {
	value, ok := boolProperty(props, name)
	return ok && value
}

func boolProperty(props map[string]dbus.Variant, name string) (bool, bool) {
	v, ok := props[name]
	if !ok {
		return false, false
	}
	value, ok := v.Value().(bool)
	return value, ok
}

func stringProperty(props map[string]dbus.Variant, name string) (string, bool) {
	v, ok := props[name]
	if !ok {
		return "", false
	}
	value, ok := v.Value().(string)
	return value, ok
}

func stringSliceProperty(props map[string]dbus.Variant, name string) []string {
	v, ok := props[name]
	if !ok {
		return nil
	}
	switch value := v.Value().(type) {
	case []string:
		return value
	case []any:
		result := make([]string, 0, len(value))
		for _, item := range value {
			if s, ok := item.(string); ok {
				result = append(result, s)
			}
		}
		return result
	default:
		return nil
	}
}

func int16Property(props map[string]dbus.Variant, name string) (int16, bool) {
	v, ok := props[name]
	if !ok {
		return 0, false
	}
	switch value := v.Value().(type) {
	case int16:
		return value, true
	case int32:
		return int16(value), true
	case int:
		return int16(value), true
	default:
		return 0, false
	}
}

func isDBusError(err error, name string) bool {
	var pointer *dbus.Error
	if errors.As(err, &pointer) {
		return pointer.Name == name
	}
	var value dbus.Error
	if errors.As(err, &value) {
		return value.Name == name
	}
	return false
}
