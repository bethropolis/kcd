package ipc

import (
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/plugin"
)

func (s *Server) handleWatch(conn net.Conn, payload []byte) {
	defer conn.Close()

	// Clear the request-line deadline: a watch client sends nothing more,
	// so it would fire spuriously and look like a dead peer to the reader
	// goroutine below.
	_ = conn.SetReadDeadline(time.Time{})

	var p WatchPayload
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &p)
	}

	bus := s.handler.bus
	if bus == nil {
		s.writeResponse(conn, Response{OK: false, Error: "event bus not enabled"})
		return
	}

	// An empty filter matches everything except the opt-in types, which
	// Subscriber.matches handles — see events.OptInOnly.
	var filters []events.EventType
	for _, e := range p.Events {
		filters = append(filters, events.EventType(e))
	}
	handlesNotifications := false
	for _, capability := range p.Handles {
		if capability == "notifications" {
			handlesNotifications = true
			break
		}
	}
	if handlesNotifications && len(filters) == 0 {
		// An empty filter means every non-opt-in type; notification is
		// opt-in, so spell out all non-opt-in types plus notification
		// explicitly. Adding types to an empty list alone would turn it
		// into a two-type allowlist and silently drop device/battery/etc.
		optIn := make(map[events.EventType]bool, len(events.OptInOnly()))
		for _, t := range events.OptInOnly() {
			optIn[t] = true
		}
		for _, t := range events.All() {
			if !optIn[t] {
				filters = append(filters, t)
			}
		}
		filters = append(filters, events.TypeNotification)
	}
	if handlesNotifications && len(filters) > 0 {
		for _, wanted := range []events.EventType{events.TypeNotification, events.TypeNotificationCanceled} {
			found := false
			for _, filter := range filters {
				if filter == wanted {
					found = true
					break
				}
			}
			if !found {
				filters = append(filters, wanted)
			}
		}
	}

	// Subscribe before the snapshot. The snapshot is built after this point,
	// so any connection event during the initial write is queued rather than
	// lost. The snapshot carries the bus sequence at subscribe time, and the
	// ring replay below de-duplicates queued events by seq.
	sub := bus.Subscribe(events.WatchSubscriberCap, filters...)
	defer sub.Close()

	// Watch clients send nothing after subscribing, so any read completion
	// (EOF, error, or an unexpected byte) means the peer is gone. A timeout
	// is the exception: no peer data arrived, an expired deadline is not a
	// dead peer. Closing the subscriber ends the range loop below (closing
	// the conn alone would not: nothing writes until the next event);
	// without this a killed client leaks its subscriber indefinitely at
	// idle, and HasSubscribers keeps work (SMS arming, media polling)
	// running for nobody. The deferred sub.Close() then no-ops.
	go func() {
		buf := make([]byte, 1)
		for {
			n, err := conn.Read(buf)
			if n > 0 {
				break
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				// Clearing makes the next Read block instead of
				// returning the same expired deadline forever.
				_ = conn.SetReadDeadline(time.Time{})
				continue
			}
			break
		}
		sub.Close()
		_ = conn.Close()
	}()

	snapshotSeq := bus.CurrentSeq()
	if handlesNotifications && !s.readOnly && s.handler.plugins != nil {
		for _, pl := range s.handler.plugins.All() {
			if supplier, ok := pl.(plugin.NotificationHandlerSupplier); ok {
				defer supplier.AcquireNotificationHandler()()
			}
		}
	}

	s.writeResponse(conn, Response{OK: true})

	// Initial writes get the same bounded deadline as the live loop: a
	// stalled client must not block here while holding the notification
	// suppression lease acquired above.
	writeLine := func(data []byte) error {
		return writeWithDeadline(conn, data, ipcWriteDeadline)
	}

	// Full-state snapshot first so clients boot complete from this connection
	// alone — no bootstrap calls, no hydration races. Sent despite filters.
	snap := BuildSnapshot(s.handler.devices, s.handler.plugins)
	if s.readOnly {
		// The snapshot is unconditional, so opt-in filtering cannot protect
		// it: a pending pairing's verificationKey is a secret a read-only
		// reader must never receive.
		for i := range snap.Devices {
			snap.Devices[i].VerificationKey = ""
		}
	}
	snapEv := map[string]interface{}{
		"type":      events.TypeStateSnapshot,
		"seq":       snapshotSeq,
		"timestamp": time.Now().UTC(),
		"payload":   snap,
	}
	data, _ := json.Marshal(snapEv)
	data = append(data, '\n')
	if err := writeLine(data); err != nil {
		return
	}

	// Initial State Dump, filtered like live events: a client that asked only
	// for battery updates must not receive device.connected or replayed
	// connectivity/media events it did not subscribe to. The snapshot above
	// remains unconditional by design.
	devs := s.handler.devices.Connected()
	for _, dev := range devs {
		if events.MatchesFilters(events.TypeDeviceConnected, filters) {
			devData := map[string]interface{}{
				"id":             dev.ID(),
				"name":           dev.Name(),
				"type":           dev.Type(),
				"connectedSince": dev.ConnectedSince().UnixNano(),
			}

			initEv := map[string]interface{}{
				"type":      "device.connected",
				"deviceId":  dev.ID(),
				"timestamp": time.Now().UTC(),
				"payload":   devData,
			}
			data, _ = json.Marshal(initEv)
			data = append(data, '\n')
			if err := writeLine(data); err != nil {
				return
			}
		}

		// Only with an actual reading: a fresh pair would otherwise publish
		// a bogus stable 0%. Same skip-if-absent rule as connectivity.
		if dev.HasBattery() && events.MatchesFilters(events.TypeBatteryUpdate, filters) {
			charge, charging := dev.GetBattery()
			batEv := map[string]interface{}{
				"type":      "battery.update",
				"deviceId":  dev.ID(),
				"timestamp": time.Now().UTC(),
				"payload": map[string]interface{}{
					"charge":       charge,
					"charging":     charging,
					"batteryAgeMs": dev.BatteryAge().Milliseconds(),
				},
			}
			data, _ = json.Marshal(batEv)
			data = append(data, '\n')
			if err := writeLine(data); err != nil {
				return
			}
		}

		if s.handler.plugins != nil {
			for _, pl := range s.handler.plugins.All() {
				if rep, ok := pl.(plugin.Replayer); ok {
					for _, ev := range rep.Replay(dev.ID()) {
						if !events.MatchesFilters(ev.Type, filters) {
							continue
						}
						if ev.Timestamp.IsZero() {
							ev.Timestamp = time.Now().UTC()
						}
						data, _ = json.Marshal(ev)
						data = append(data, '\n')
						if err := writeLine(data); err != nil {
							return
						}
					}
				}
			}
		}
	}

	sentSeq := p.Since
	if sentSeq == 0 {
		// Without a resume cursor, queued live events start after the
		// snapshot sequence; anything at or before it predates the snapshot.
		sentSeq = snapshotSeq
	}
	if p.Since > 0 {
		replay, gap := bus.EventsSince(p.Since, filters...)
		if gap {
			gapEvent, _ := json.Marshal(events.Event{Type: events.TypeStreamGap, Payload: map[string]any{"since": p.Since}})
			if err := writeLine(append(gapEvent, '\n')); err != nil {
				return
			}
			// The client resets its cursor on the gap. Do not keep the stale
			// pre-restart sequence here or live events would be suppressed.
			sentSeq = 0
		}
		for _, ev := range replay {
			data, _ := json.Marshal(ev)
			if err := writeLine(append(data, '\n')); err != nil {
				return
			}
			if ev.Seq > sentSeq {
				sentSeq = ev.Seq
			}
		}
	}

	for ev := range sub.C {
		// Events published between Subscribe and the replay may be both in
		// the ring and the subscriber channel; send each sequence once.
		if ev.Seq != 0 && ev.Seq <= sentSeq {
			continue
		}
		data, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		data = append(data, '\n')
		// A live-but-never-reading client must not pin this goroutine on a
		// full socket buffer forever.
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := conn.Write(data); err != nil {
			return // connection likely closed
		}
		if ev.Seq > sentSeq {
			sentSeq = ev.Seq
		}
	}
}
