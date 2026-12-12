//go:build linux

package bluetooth

import (
	"context"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/bethropolis/kcd/internal/log"
)

const (
	bluezService      = "org.bluez"
	profileManager    = "org.bluez.ProfileManager1"
	profileInterface  = "org.bluez.Profile1"
	deviceInterface   = "org.bluez.Device1"
	adapterInterface  = "org.bluez.Adapter1"
	objectManagerPath = dbus.ObjectPath("/")
)

// Backend returns the Bluetooth backend name for this platform.
func Backend() string { return "BlueZ" }

// Probe checks that BlueZ is running and exposes a powered adapter. It does
// not register a profile or change adapter state.
func Probe(ctx context.Context, adapter string) error {
	bus, err := dbus.SystemBus()
	if err != nil {
		return fmt.Errorf("bluetooth: system bus: %w", err)
	}
	if !bus.SupportsUnixFDs() {
		return fmt.Errorf("bluetooth: system bus does not support Unix file descriptors")
	}
	var hasOwner bool
	obj := bus.Object("org.freedesktop.DBus", dbus.ObjectPath("/org/freedesktop/DBus"))
	if call := obj.CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, bluezService); call.Err == nil {
		_ = call.Store(&hasOwner)
	}
	if !hasOwner {
		return fmt.Errorf("bluetooth: BlueZ is not running")
	}
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	manager := bus.Object(bluezService, objectManagerPath)
	call := manager.CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil {
		return fmt.Errorf("bluetooth: list BlueZ objects: %w", call.Err)
	}
	if err := call.Store(&objects); err != nil {
		return fmt.Errorf("bluetooth: decode BlueZ objects: %w", err)
	}
	want := ""
	if strings.TrimSpace(adapter) != "" {
		want = "/org/bluez/" + strings.TrimSpace(adapter)
	}
	for path, ifaces := range objects {
		props := ifaces[adapterInterface]
		if props == nil {
			continue
		}
		if want != "" && string(path) != want {
			continue
		}
		if powered, ok := props["Powered"]; ok {
			if value, ok := powered.Value().(bool); ok && value {
				return nil
			}
		}
	}
	if want != "" {
		return fmt.Errorf("bluetooth: adapter %s is missing or powered off", strings.TrimSpace(adapter))
	}
	return fmt.Errorf("bluetooth: no powered adapter found")
}

// dbusRegistrar is the real BlueZ system-bus implementation.
type dbusRegistrar struct {
	bus  *dbus.Conn
	path dbus.ObjectPath

	mu       sync.Mutex
	exported bool
}

func (r *dbusRegistrar) Export(p *profile) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exported {
		return nil
	}
	if err := r.bus.Export(p, r.path, profileInterface); err != nil {
		return err
	}
	r.exported = true
	return nil
}

func (r *dbusRegistrar) Register(ctx context.Context) error {
	opts := map[string]dbus.Variant{
		"Name":                  dbus.MakeVariant("kcd"),
		"RequireAuthentication": dbus.MakeVariant(true),
		"AutoConnect":           dbus.MakeVariant(false),
	}
	obj := r.bus.Object(bluezService, dbus.ObjectPath("/org/bluez"))
	return obj.CallWithContext(ctx, profileManager+".RegisterProfile", 0, r.path, ServiceUUID, opts).Err
}

func (r *dbusRegistrar) Unregister(ctx context.Context) error {
	obj := r.bus.Object(bluezService, dbus.ObjectPath("/org/bluez"))
	return obj.CallWithContext(ctx, profileManager+".UnregisterProfile", 0, r.path).Err
}

func (r *dbusRegistrar) Unexport() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.exported {
		return nil
	}
	r.exported = false
	return r.bus.Export(nil, r.path, profileInterface)
}

func (r *dbusRegistrar) WatchOwner(ctx context.Context) (<-chan bool, func(), error) {
	opts := []dbus.MatchOption{
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchObjectPath(dbus.ObjectPath("/org/freedesktop/DBus")),
		dbus.WithMatchArg(0, bluezService),
	}
	if err := r.bus.AddMatchSignal(opts...); err != nil {
		return nil, nil, err
	}
	signals := make(chan *dbus.Signal, 16)
	r.bus.Signal(signals)
	out := make(chan bool, 4)
	done := make(chan struct{})
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			close(done)
			r.bus.RemoveSignal(signals)
			// A wedged system bus must not hold up daemon shutdown; the
			// match rule is harmless if this best-effort removal is lost.
			go func() { _ = r.bus.RemoveMatchSignal(opts...) }()
		})
	}
	go func() {
		defer close(out)
		// Report the current owner so a registration failure at startup can
		// recover even if BlueZ does not change owner again.
		var hasOwner bool
		busObj := r.bus.Object("org.freedesktop.DBus", dbus.ObjectPath("/org/freedesktop/DBus"))
		if call := busObj.CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, bluezService); call.Err == nil {
			_ = call.Store(&hasOwner)
		}
		select {
		case out <- hasOwner:
		case <-done:
			return
		case <-ctx.Done():
			return
		}
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case sig, ok := <-signals:
				if !ok {
					return
				}
				if sig == nil || sig.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(sig.Body) < 3 {
					continue
				}
				name, _ := sig.Body[0].(string)
				if name != bluezService {
					continue
				}
				newOwner, _ := sig.Body[2].(string)
				select {
				case out <- newOwner != "":
				case <-done:
					return
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, cancel, nil
}

// bluezPlatform is the BlueZ/D-Bus backend. The registrar methods come from the
// embedded dbusRegistrar.
type bluezPlatform struct {
	*dbusRegistrar

	bus     *dbus.Conn
	adapter string
	deliver func(address string, raw net.Conn, incoming bool)
	logger  log.Logger
}

func newPlatform(adapter string, logger log.Logger, deliver func(address string, raw net.Conn, incoming bool), _publishIncoming ...bool) (platform, error) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, fmt.Errorf("bluetooth: system bus: %w", err)
	}
	if !bus.SupportsUnixFDs() {
		return nil, fmt.Errorf("bluetooth: system bus does not support Unix file descriptors")
	}
	profPath := dbus.ObjectPath(fmt.Sprintf("/org/kcd/Profile1/%d", os.Getpid()))
	return &bluezPlatform{
		dbusRegistrar: &dbusRegistrar{bus: bus, path: profPath},
		bus:           bus,
		adapter:       strings.TrimSpace(adapter),
		deliver:       deliver,
		logger:        logger,
	}, nil
}

// Dial resolves the paired device and asks BlueZ to connect the KDE Connect
// profile. The RFCOMM descriptor arrives later through Profile1.NewConnection.
func (p *bluezPlatform) Dial(ctx context.Context, address string) error {
	path, err := p.devicePath(ctx, address)
	if err != nil {
		return err
	}
	obj := p.bus.Object(bluezService, path)
	call := obj.CallWithContext(ctx, deviceInterface+".ConnectProfile", 0, ServiceUUID)
	if call.Err != nil && alreadyConnectedError(call.Err) {
		// The previous profile can survive a dropped RFCOMM link in BlueZ.
		// Tear it down explicitly and retry once instead of surfacing a
		// misleading connection failure to the reconnect loop.
		p.logger.Debug("bluetooth: profile already connected, retrying",
			log.String("address", address))
		_ = obj.CallWithContext(ctx, deviceInterface+".DisconnectProfile", 0, ServiceUUID).Err
		timer := time.NewTimer(750 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("bluetooth: wait for profile reset %s: %w", address, ctx.Err())
		case <-timer.C:
		}
		call = obj.CallWithContext(ctx, deviceInterface+".ConnectProfile", 0, ServiceUUID)
	}
	if call.Err != nil {
		return fmt.Errorf("bluetooth: connect profile %s: %w", address, call.Err)
	}
	return nil
}

// Close releases the backend. The godbus system connection is shared with the
// rest of the process, so it is not closed here.
func (p *bluezPlatform) Close() error { return nil }

// Status reads adapter power and paired devices from BlueZ. It uses one
// GetManagedObjects call so the snapshot is consistent and adds no polling.
func (p *bluezPlatform) Status(ctx context.Context) (Status, error) {
	objects, err := p.managedObjects(ctx)
	if err != nil {
		return Status{}, err
	}
	return bluezStatus(objects, p.adapter), nil
}

func (p *bluezPlatform) managedObjects(ctx context.Context) (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, error) {
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	obj := p.bus.Object(bluezService, objectManagerPath)
	call := obj.CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil {
		return nil, fmt.Errorf("bluetooth: list BlueZ objects: %w", call.Err)
	}
	if err := call.Store(&objects); err != nil {
		return nil, fmt.Errorf("bluetooth: decode BlueZ objects: %w", err)
	}
	return objects, nil
}

// bluezStatus converts BlueZ object properties into the transport status. It is
// pure so adapter filtering and pairing selection are testable without D-Bus.
func bluezStatus(objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant, adapter string) Status {
	adapter = strings.TrimSpace(adapter)
	prefix := ""
	if adapter != "" {
		prefix = "/org/bluez/" + adapter
	}
	status := Status{}
	for path, ifaces := range objects {
		props := ifaces[adapterInterface]
		if props == nil {
			continue
		}
		if prefix != "" && string(path) != prefix {
			continue
		}
		if powered, ok := boolProperty(props, "Powered"); ok && powered {
			status.PowerOn = true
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
		paired, _ := boolProperty(props, "Paired")
		if !paired {
			continue
		}
		address := stringProperty(props, "Address")
		address, err := NormalizeAddress(address)
		if err != nil {
			// The state file and BlueZ cache are not trusted to hold a valid
			// address; skip an unparseable row instead of reporting a device
			// that cannot be dialled.
			continue
		}
		name := stringProperty(props, "Alias")
		if name == "" {
			name = stringProperty(props, "Name")
		}
		connected, _ := boolProperty(props, "Connected")
		status.Devices = append(status.Devices, PairedDevice{
			Address:   address,
			Name:      name,
			Paired:    true,
			Connected: connected,
		})
	}
	sort.Slice(status.Devices, func(i, j int) bool {
		return status.Devices[i].Address < status.Devices[j].Address
	})
	return status
}

func boolProperty(props map[string]dbus.Variant, name string) (bool, bool) {
	value, ok := props[name]
	if !ok {
		return false, false
	}
	typed, ok := value.Value().(bool)
	return typed, ok
}

func stringProperty(props map[string]dbus.Variant, name string) string {
	value, ok := props[name]
	if !ok {
		return ""
	}
	typed, _ := value.Value().(string)
	return typed
}

func (p *bluezPlatform) addressForDevice(ctx context.Context, device dbus.ObjectPath) (string, error) {
	var value dbus.Variant
	obj := p.bus.Object(bluezService, device)
	if call := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, deviceInterface, "Address"); call.Err != nil {
		return "", call.Err
	} else if err := call.Store(&value); err != nil {
		return "", err
	}
	address, ok := value.Value().(string)
	if !ok {
		return "", fmt.Errorf("bluetooth: device address is not a string")
	}
	return address, nil
}

func (p *bluezPlatform) devicePath(ctx context.Context, address string) (dbus.ObjectPath, error) {
	objects, err := p.managedObjects(ctx)
	if err != nil {
		return "", err
	}
	prefix := ""
	if p.adapter != "" {
		prefix = "/org/bluez/" + p.adapter
	}
	for path, ifaces := range objects {
		props := ifaces[deviceInterface]
		if props == nil {
			continue
		}
		if prefix != "" && !strings.HasPrefix(string(path), prefix+"/") {
			continue
		}
		v, ok := props["Address"]
		if !ok {
			continue
		}
		if got, ok := v.Value().(string); ok && strings.EqualFold(got, address) {
			return path, nil
		}
	}
	return "", fmt.Errorf("bluetooth: device %s is not known to BlueZ; pair it first", address)
}

// alreadyConnectedError recognises the BlueZ strings emitted when an existing
// RFCOMM profile blocks ConnectProfile.
func alreadyConnectedError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "br-connection-already-connected") ||
		strings.Contains(message, "alreadyexists") ||
		strings.Contains(message, "already exists")
}

func closeUnixFD(fd dbus.UnixFD) {
	file := os.NewFile(uintptr(fd), "rfcomm")
	if file != nil {
		_ = file.Close()
	}
}
