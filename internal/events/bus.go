package events

import (
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

// EventType defines the kind of event being broadcast.
type EventType string

// Known event types.
const (
	TypeDeviceAdded        EventType = "device.added"
	TypeDeviceRemoved      EventType = "device.removed"
	TypeDeviceConnected    EventType = "device.connected"
	TypeDeviceDisconnected EventType = "device.disconnected"
	TypePairRequested      EventType = "pair.requested"
	TypePairAccepted       EventType = "pair.accepted"
	TypePairRejected       EventType = "pair.rejected"
	TypeBatteryUpdate      EventType = "battery.update"
	TypeBatteryThreshold   EventType = "battery.threshold"
	TypeNotification       EventType = "notification"
	TypeShareProgress      EventType = "share.progress"
	TypeShareComplete      EventType = "share.complete"
	TypeShareText          EventType = "share.text"
	TypeShareURL           EventType = "share.url"
	TypePingReceived       EventType = "ping.received"
	TypeTelephonyRinging   EventType = "telephony.ringing"
	TypeTelephonyMissed    EventType = "telephony.missed"
	TypeTelephonyTalking   EventType = "telephony.talking"
	TypeTelephonyCanceled  EventType = "telephony.canceled"
	TypeConnectivityUpdate EventType = "connectivity.update"
	TypeSftpMount          EventType = "sftp.mount"
	// TypeSftpMounted and TypeSftpUnmounted report mount state transitions,
	// unlike TypeSftpMount which fires when credentials arrive.
	TypeSftpMounted   EventType = "sftp.mounted"
	TypeSftpUnmounted EventType = "sftp.unmounted"
	// TypeRunCommandOutput reports locally executed command output.
	TypeRunCommandOutput     EventType = "runcommand.output"
	TypeNotificationCanceled EventType = "notification.canceled"
	TypeVolumeUpdate         EventType = "volume.update"
	TypeLockState            EventType = "lock.state"
	TypeSMSIncoming          EventType = "sms.incoming"
	TypeSMSAttachment        EventType = "sms.attachment"
	TypeRingReceived         EventType = "ring.received"
	TypeContactsUpdated      EventType = "contacts.updated"
	TypeMprisUpdate          EventType = "mpris.update"
	TypeStateSnapshot        EventType = "state.snapshot"
	TypeStreamGap            EventType = "stream.gap"
	TypePrompt               EventType = "prompt"
	TypeDigitizerSession     EventType = "digitizer.session"
)

// All returns every known event type. TestAllMatchesConstants keeps it in step
// with the constants above.
func All() []EventType {
	return []EventType{
		TypeDeviceAdded, TypeDeviceRemoved, TypeDeviceConnected, TypeDeviceDisconnected,
		TypePairRequested, TypePairAccepted, TypePairRejected,
		TypeBatteryUpdate, TypeBatteryThreshold,
		TypeNotification, TypeNotificationCanceled,
		TypeShareProgress, TypeShareComplete, TypeShareText, TypeShareURL,
		TypePingReceived, TypeConnectivityUpdate,
		TypeTelephonyRinging, TypeTelephonyMissed, TypeTelephonyTalking, TypeTelephonyCanceled,
		TypeSftpMount, TypeSftpMounted, TypeSftpUnmounted,
		TypeRunCommandOutput,
		TypeVolumeUpdate,
		TypeLockState,
		TypeSMSIncoming, TypeSMSAttachment,
		TypeRingReceived, TypeContactsUpdated,
		TypeMprisUpdate, TypeStateSnapshot, TypeStreamGap, TypePrompt,
		TypeDigitizerSession,
	}
}

// AllTypes returns event names for IPC capability discovery.
func AllTypes() []string {
	types := All()
	result := make([]string, len(types))
	for i, typ := range types {
		result[i] = string(typ)
	}
	return result
}

const (
	// DefaultSubscriberCap is the channel buffer size for plugin-internal
	// subscribers (battery test waits, sftp credential waits, etc.).
	DefaultSubscriberCap = 64

	// WatchSubscriberCap is the channel buffer for the kcd watch IPC stream.
	// Larger to tolerate slow CLI consumers (jq, SSH, slow terminals).
	WatchSubscriberCap = 256
)

// OptInOnly lists types a subscriber must name: unfiltered Subscribe skips
// them. These carry private content (message and notification bodies,
// telephony numbers/thumbnails, command output, shared text/URLs, pairing
// verification codes), so bare watch — and the read-only socket, which
// admits every non-opt-in type — never receives them implicitly.
func OptInOnly() []EventType {
	return []EventType{
		TypeSMSIncoming, TypeSMSAttachment, TypePrompt,
		TypeNotification,
		TypeTelephonyRinging, TypeTelephonyMissed, TypeTelephonyTalking, TypeTelephonyCanceled,
		TypeRunCommandOutput,
		TypeShareText, TypeShareURL,
		TypePairRequested,
	}
}

// Event represents a single occurrence of something interesting in the daemon.
type Event struct {
	Seq       uint64    `json:"seq,omitempty"`
	Type      EventType `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	DeviceID  string    `json:"deviceId,omitempty"`
	Payload   any       `json:"payload,omitempty"`
}

// Subscriber receives events.
type Subscriber struct {
	C       <-chan Event
	filters []EventType
	ch      chan Event
	id      uint64
	bus     *Bus
}

// Close unsubscribes from the bus.
func (s *Subscriber) Close() {
	s.bus.unsubscribe(s.id)
}

func (s *Subscriber) matches(typ EventType) bool {
	// Unfiltered subscribers get everything except opt-in types. Enforced
	// here (not callers) so no future path can leak bodies; HasSubscribers
	// arms on this same predicate, making subscription the permission.
	if len(s.filters) == 0 {
		return !isOptInOnly(typ)
	}
	for _, f := range s.filters {
		if f == typ {
			return true
		}
	}
	return false
}

var optInOnlySet = func() map[EventType]bool {
	set := make(map[EventType]bool, len(OptInOnly()))
	for _, typ := range OptInOnly() {
		set[typ] = true
	}
	return set
}()

func isOptInOnly(typ EventType) bool {
	return optInOnlySet[typ]
}

// Bus distributes events to multiple subscribers.
type Bus struct {
	mu          sync.RWMutex
	subscribers map[uint64]*Subscriber
	nextID      uint64
	logger      log.Logger
	// changeHooks run lock-free after every subscribe/unsubscribe, so producers
	// start/stop with the audience instead of polling HasSubscribers on a timer.
	changeHooks []func()
	seq         uint64
	ring        []Event
}

const eventReplayCapacity = 256

// NewBus creates a new event bus.
func NewBus(logger log.Logger) *Bus {
	return &Bus{
		subscribers: make(map[uint64]*Subscriber),
		logger:      logger.With(log.String("component", "events")),
	}
}

// Subscribe returns a subscriber for matching events; capacity sets the buffer
// (0 for the standard 64), and empty filters match everything but opt-in types.
func (b *Bus) Subscribe(capacity int, filters ...EventType) *Subscriber {
	b.mu.Lock()

	b.nextID++
	id := b.nextID
	if capacity <= 0 {
		capacity = DefaultSubscriberCap
	}
	ch := make(chan Event, capacity)

	sub := &Subscriber{
		C:       ch,
		filters: filters,
		ch:      ch,
		id:      id,
		bus:     b,
	}

	b.subscribers[id] = sub
	b.logger.Debug("new subscriber", log.Uint64("id", id), log.Int("filters", len(filters)))
	b.mu.Unlock()
	b.notifyChange()
	return sub
}

func (b *Bus) unsubscribe(id uint64) {
	b.mu.Lock()

	removed := false
	if sub, ok := b.subscribers[id]; ok {
		close(sub.ch)
		delete(b.subscribers, id)
		b.logger.Debug("subscriber removed", log.Uint64("id", id))
		removed = true
	}
	b.mu.Unlock()
	if removed {
		b.notifyChange()
	}
}

// OnSubscriberChange hooks every subscribe/unsubscribe, run lock-free and
// quick; register before subscribers arrive, since hooks do not replay.
func (b *Bus) OnSubscriberChange(fn func()) {
	b.mu.Lock()
	b.changeHooks = append(b.changeHooks, fn)
	b.mu.Unlock()
}

func (b *Bus) notifyChange() {
	b.mu.RLock()
	hooks := make([]func(), len(b.changeHooks))
	copy(hooks, b.changeHooks)
	b.mu.RUnlock()
	for _, fn := range hooks {
		fn()
	}
}

// HasSubscribers reports whether a live subscriber would receive the type
// (bare subscribers match everything). Scanned on demand; counts are tiny.
func (b *Bus) HasSubscribers(typ EventType) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, sub := range b.subscribers {
		if sub.matches(typ) {
			return true
		}
	}
	return false
}

// HasExplicitSubscribers reports whether a subscriber named typ directly in
// its filter list. Bare subscribers intentionally do not count.
func (b *Bus) HasExplicitSubscribers(typ EventType) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, sub := range b.subscribers {
		for _, filter := range sub.filters {
			if filter == typ {
				return true
			}
		}
	}
	return false
}

// Publish broadcasts an event to all interested subscribers.
func (b *Bus) Publish(typ EventType, deviceID string, payload any) {
	b.mu.Lock()
	b.seq++
	ev := Event{
		Seq:       b.seq,
		Type:      typ,
		Timestamp: time.Now().UTC(),
		DeviceID:  deviceID,
		Payload:   payload,
	}

	b.ring = append(b.ring, ev)
	if len(b.ring) > eventReplayCapacity {
		b.ring = b.ring[len(b.ring)-eventReplayCapacity:]
	}

	for _, sub := range b.subscribers {
		if sub.matches(typ) {
			select {
			case sub.ch <- ev:
			default:
				b.logger.Warn("subscriber channel full, dropping event",
					log.Uint64("id", sub.id),
					log.String("type", string(typ)),
					log.String("device_id", deviceID))
			}
		}
	}
	b.mu.Unlock()
}

// CurrentSeq returns the sequence number of the most recently published
// event, or zero when nothing has been published yet. Watch handlers stamp
// it on the state snapshot so clients can resume from exactly that point.
func (b *Bus) CurrentSeq() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.seq
}

// MatchesFilters reports whether typ passes a subscriber filter list, using
// the same rule as Subscribe: an empty list admits every type except the
// opt-in types, and a non-empty list admits only the named types.
func MatchesFilters(typ EventType, filters []EventType) bool {
	return matchesFilters(typ, filters)
}

// EventsSince returns buffered matching events after since and reports whether
// the requested sequence predates the retained replay window.
func (b *Bus) EventsSince(since uint64, filters ...EventType) ([]Event, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	// A daemon restart resets the bus sequence. A client resuming with the old
	// counter must receive a gap signal so it can request a fresh snapshot;
	// otherwise every new event would look older than its cursor.
	if since > b.seq {
		return nil, true
	}
	if len(b.ring) == 0 || since == 0 {
		return nil, false
	}
	gap := since+1 < b.ring[0].Seq
	result := make([]Event, 0)
	for _, ev := range b.ring {
		if ev.Seq <= since || !matchesFilters(ev.Type, filters) {
			continue
		}
		result = append(result, ev)
	}
	return result, gap
}

func matchesFilters(typ EventType, filters []EventType) bool {
	if len(filters) == 0 {
		return !isOptInOnly(typ)
	}
	for _, filter := range filters {
		if filter == typ {
			return true
		}
	}
	return false
}
