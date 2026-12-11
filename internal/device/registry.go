package device

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/events"
)

// Registry manages the set of known devices in memory.
type Registry struct {
	devices sync.Map // map[string]*Device (keyed by device ID)
	bus     *events.Bus
	saveMu  sync.Mutex
}

// NewRegistry creates a new empty device registry.
func NewRegistry(bus *events.Bus) *Registry {
	return &Registry{
		bus: bus,
	}
}

// Add inserts or replaces a device in the registry.
func (r *Registry) Add(d *Device) {
	d.SetBus(r.bus)
	r.devices.Store(d.ID(), d)
	if r.bus != nil {
		// The full device view, not just the name: receivers would otherwise
		// invent state and wait for the next snapshot to be corrected.
		r.bus.Publish(events.TypeDeviceAdded, d.ID(), d.Info())
	}
}

// GetOrCreate atomically returns the registered device, creating and
// registering one via factory when absent. Exactly one creator wins under
// concurrent sightings/handshakes and publishes device.added; a plain
// Get-then-Add splits one identity into two live Device objects.
func (r *Registry) GetOrCreate(id string, factory func() *Device) (*Device, bool) {
	if v, ok := r.devices.Load(id); ok {
		return v.(*Device), false
	}
	candidate := factory()
	actual, loaded := r.devices.LoadOrStore(id, candidate)
	if loaded {
		return actual.(*Device), false
	}
	candidate.SetBus(r.bus)
	if r.bus != nil {
		r.bus.Publish(events.TypeDeviceAdded, candidate.ID(), candidate.Info())
	}
	return candidate, true
}

// Remove deletes a device from the registry.
func (r *Registry) Remove(id string) {
	r.devices.Delete(id)
	if r.bus != nil {
		r.bus.Publish(events.TypeDeviceRemoved, id, nil)
	}
}

// Get finds a device by its ID.
func (r *Registry) Get(id string) (*Device, bool) {
	v, ok := r.devices.Load(id)
	if !ok {
		return nil, false
	}
	return v.(*Device), true
}

// List returns all devices currently in the registry, sorted by ID so
// snapshots and the persisted devices.json are stable across calls.
func (r *Registry) List() []*Device {
	var list []*Device
	r.devices.Range(func(_, value any) bool {
		list = append(list, value.(*Device))
		return true
	})
	slices.SortFunc(list, func(a, b *Device) int { return cmp.Compare(a.ID(), b.ID()) })
	return list
}

// Connected returns only devices that currently have an active connection.
func (r *Registry) Connected() []*Device {
	var list []*Device
	r.devices.Range(func(_, value any) bool {
		dev := value.(*Device)
		if dev.IsConnected() {
			list = append(list, dev)
		}
		return true
	})
	return list
}

// AllPairedDevicesConnected returns true if there is at least one paired device
// and all paired devices are currently connected.
func (r *Registry) AllPairedDevicesConnected() bool {
	allConnected := true
	hasPaired := false

	r.devices.Range(func(_, value any) bool {
		dev := value.(*Device)
		if dev.State() == StatePaired {
			hasPaired = true
			if !dev.IsConnected() {
				allConnected = false
				return false
			}
		}
		return true
	})

	return hasPaired && allConnected
}

// Prune removes stale devices (unpaired, disconnected, past threshold),
// skipping paired and connected ones. Silent; returns the removal count.
func (r *Registry) Prune(threshold time.Duration) int {
	if threshold <= 0 {
		return 0
	}
	var pruned int
	r.devices.Range(func(key, value any) bool {
		dev := value.(*Device)
		if dev.State() == StatePaired || dev.IsConnected() {
			return true
		}
		lastSeen := dev.LastSeen()
		if lastSeen.IsZero() || time.Since(lastSeen) > threshold {
			r.devices.Delete(key)
			pruned++
		}
		return true
	})
	return pruned
}

// reconnectBackoffBase is the first retry delay for reconnect backoff;
// callers may override it via the initial parameter (tests do).
const reconnectBackoffBase = 2 * time.Second

// ReconnectBackoff calculates exponential backoff duration based on attempts.
// Caps out at maxDuration.
func ReconnectBackoff(attempt int, maxDuration time.Duration, initial ...time.Duration) time.Duration {
	base := reconnectBackoffBase
	if len(initial) > 0 && initial[0] > 0 {
		base = initial[0]
	}
	if maxDuration <= 0 {
		return 0
	}
	delay := min(base, maxDuration)
	for i := 0; i < attempt && delay < maxDuration; i++ {
		if delay > maxDuration/2 {
			return maxDuration
		}
		delay *= 2
	}
	return delay
}
