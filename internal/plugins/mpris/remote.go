package mpris

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

// canonicalActions maps lowercase action names to the phone's spelling.
var canonicalActions = map[string]string{
	"play":      "Play",
	"pause":     "Pause",
	"playpause": "PlayPause",
	"next":      "Next",
	"previous":  "Previous",
	"stop":      "Stop",
}

// CanonicalAction returns the phone's spelling of action, or action if unknown.
func CanonicalAction(action string) string {
	if c, ok := canonicalActions[strings.ToLower(action)]; ok {
		return c
	}
	return action
}

// SendAction sends a single control request; relative seeks resolve to
// SetPosition or error out.
func (p *MPRISPlugin) SendAction(dev device.Peer, player, action string, seek, setPosition *int64, volume *int) error {
	if setPosition == nil && seek != nil {
		state := p.RemoteState(dev.ID())
		if state == nil {
			// Phones ignore Seek: without a tracked position there is nothing
			// to resolve, and sending it would report false success.
			return fmt.Errorf(
				"cannot apply a relative seek for %s: no playback position known yet (the phone has not reported one, or it was cleared by a disconnect); retry, or pass an absolute setPosition",
				player)
		}
		pos := max(state.Pos+*seek, 0)
		if state.Length > 0 {
			pos = min(pos, state.Length)
		}
		setPosition, seek = &pos, nil
	}
	if setPosition != nil {
		seek = nil // send only one
	}
	body := MPRISRequest{
		Player:      player,
		Action:      CanonicalAction(action),
		SetVolume:   volume,
		Seek:        seek,
		SetPosition: setPosition,
	}
	pkt, err := protocol.NewPacket("kdeconnect.mpris.request", body)
	if err != nil {
		return err
	}
	if err := dev.Send(pkt); err != nil {
		return err
	}
	if setPosition != nil {
		// A remote seek request does not guarantee the phone will push a fresh
		// position immediately; ask for one so watch clients can re-anchor their
		// timeline without waiting for the periodic state poll.
		if err := p.requestPlayerStatus(dev, player); err != nil {
			p.logger.Warn("mpris: state refresh after seek failed",
				log.String("device_id", dev.ID()), log.String("player", player), log.Error(err))
		}
	}
	return nil
}

// requestPlayerList sends a request for the remote device's active player list.
func (p *MPRISPlugin) requestPlayerList(dev device.Peer) error {
	body := MPRISRequest{RequestPlayerList: true}
	pkt, err := protocol.NewPacket("kdeconnect.mpris.request", body)
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

// requestPlayerStatus sends a requestNowPlaying + requestVolume for a specific player.
func (p *MPRISPlugin) requestPlayerStatus(dev device.Peer, player string) error {
	body := MPRISRequest{
		Player:            player,
		RequestNowPlaying: true,
		RequestVolume:     true,
	}
	pkt, err := protocol.NewPacket("kdeconnect.mpris.request", body)
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

// RequestState sends a requestNowPlaying to refresh remote state.
func (p *MPRISPlugin) RequestState(dev device.Peer, player string) error {
	if player == "" {
		return p.requestPlayerList(dev)
	}
	return p.requestPlayerStatus(dev, player)
}

// markArtPending empties unloadable kdeconnect:/ art URIs and flags them, so
// serving paths agree with events: a URL or "" with ArtPending set.
func markArtPending(np *NowPlaying) {
	if np.AlbumArtUrl != "" && strings.HasPrefix(np.AlbumArtUrl, "kdeconnect:") {
		np.AlbumArtUrl = ""
		np.ArtPending = true
	}
}

// RemoteState returns the last known NowPlaying state for a remote device,
// with position extrapolated from the last update time if playing.
func (p *MPRISPlugin) RemoteState(deviceID string) *NowPlaying {
	p.mu.RLock()
	defer p.mu.RUnlock()
	state := p.remoteStates[deviceID]
	if state == nil {
		return nil
	}
	copy := state.DeepCopy()
	copy.AlbumArtUrl = p.resolveArtURL(copy.AlbumArtUrl)
	markArtPending(copy)
	if tracker, ok := p.positionTrackers[deviceID]; ok && tracker.playing {
		elapsed := time.Since(tracker.lastPositionAt).Milliseconds()
		copy.Pos = tracker.lastPosition + elapsed
	}
	return copy
}

// RemoteStateAge returns the time since the last remote state update for a device.
// Returns a large duration if no state has been received yet.
func (p *MPRISPlugin) RemoteStateAge(deviceID string) time.Duration {
	p.mu.RLock()
	defer p.mu.RUnlock()
	t, ok := p.remoteStateTimes[deviceID]
	if !ok {
		return 365 * 24 * time.Hour // effectively "forever ago"
	}
	return time.Since(t)
}

// RemoteStates returns all known remote device player states,
// with positions extrapolated from the last update time.
func (p *MPRISPlugin) RemoteStates() map[string]*NowPlaying {
	p.mu.RLock()
	defer p.mu.RUnlock()
	result := make(map[string]*NowPlaying, len(p.remoteStates))
	for id, state := range p.remoteStates {
		if state == nil {
			continue
		}
		copy := state.DeepCopy()
		copy.AlbumArtUrl = p.resolveArtURL(copy.AlbumArtUrl)
		markArtPending(copy)
		if tracker, ok := p.positionTrackers[id]; ok && tracker.playing {
			elapsed := time.Since(tracker.lastPositionAt).Milliseconds()
			copy.Pos = tracker.lastPosition + elapsed
		}
		result[id] = copy
	}
	return result
}

// resolveArtURL maps a cached kdeconnect:// album art URI to a loadable
// file:// URL. Peer-supplied non-kdeconnect: URIs are dropped at intake,
// so the only non-kdeconnect: URL this encounters is the daemon's stamped
// cache path, which passes through.
func (p *MPRISPlugin) resolveArtURL(raw string) string {
	if raw == "" || p.artCache == nil {
		return raw
	}
	if resolved := p.artCache.Resolve(raw); resolved != "" {
		return resolved
	}
	return raw
}

// ActivePlayers returns the list of player names from all remote device states.
func (p *MPRISPlugin) ActivePlayers() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	seen := make(map[string]struct{})
	for _, state := range p.remoteStates {
		if state != nil && state.Player != "" {
			seen[state.Player] = struct{}{}
		}
	}
	players := make([]string, 0, len(seen))
	for name := range seen {
		players = append(players, name)
	}
	return players
}

func (p *MPRISPlugin) requestPlayerListOnce(dev device.Peer) {
	if !dev.IsConnected() {
		return
	}
	if err := p.requestPlayerList(dev); err != nil {
		p.logger.Debug("mpris: player list request failed", log.Error(err))
	}
}

// playerListRetryBackoff covers the gap between RFCOMM settling, the phone's
// media-session listener arming, and its MPRIS plugin becoming ready. The
// first request can legitimately arrive before any of that exists, and
// Android does not resend an unanswered player-list request.
var playerListRetryBackoff = []time.Duration{2 * time.Second, 4 * time.Second}

// requestPlayerListUntilReady sends a bounded number of player-list requests
// until the phone answers with a player list or a media state. It exits on
// disconnect, cancellation, or once data arrives, so it adds no idle timer.
func (p *MPRISPlugin) requestPlayerListUntilReady(ctx context.Context, dev device.Peer) {
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil || !dev.IsConnected() || p.hasRemoteData(dev.ID()) {
			return
		}
		if err := p.requestPlayerList(dev); err != nil {
			p.logger.Debug("mpris: player list request failed",
				log.String("device_id", dev.ID()), log.Error(err))
		}
		if attempt >= len(playerListRetryBackoff) {
			return
		}
		timer := time.NewTimer(playerListRetryBackoff[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (p *MPRISPlugin) hasRemoteData(deviceID string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	state := p.remoteStates[deviceID]
	return p.remoteLists[deviceID] || (state != nil && !state.Stale)
}

// requestMissingRemoteStates covers a subscriber that attaches after the
// connect-time requests were missed: the 5s poller only refreshes players it
// already knows, so a first mpris.update audience must seed discovery.
func (p *MPRISPlugin) requestMissingRemoteStates() {
	p.mu.RLock()
	var missing []device.Peer
	for id, dev := range p.devices {
		state := p.remoteStates[id]
		if (state == nil || state.Stale) && dev.IsConnected() {
			missing = append(missing, dev)
		}
	}
	p.mu.RUnlock()
	for _, dev := range missing {
		go p.requestPlayerListOnce(dev)
	}
}

// RefreshRemoteStates requests state for connected devices and waits briefly
// for the asynchronous replies. Without the wait, the first `kcd mpris`
// immediately after a Bluetooth connect returns an empty cache even though
// the phone answered a moment later.
func (p *MPRISPlugin) RefreshRemoteStates(ctx context.Context, devices []device.Peer, timeout time.Duration) {
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	if p.bus == nil {
		for _, dev := range devices {
			if dev.IsConnected() {
				_ = p.RequestState(dev, "")
			}
		}
		return
	}

	// Subscribe before sending so a fast reply cannot slip between the send
	// and the subscription.
	sub := p.bus.Subscribe(16, events.TypeMprisUpdate)
	defer sub.Close()

	pending := make(map[string]bool)
	for _, dev := range devices {
		if !dev.IsConnected() {
			continue
		}
		if state := p.RemoteState(dev.ID()); state == nil || state.Stale {
			pending[dev.ID()] = true
		}
		if err := p.RequestState(dev, ""); err != nil {
			p.logger.Debug("mpris: refresh request failed",
				log.String("device_id", dev.ID()), log.Error(err))
			delete(pending, dev.ID())
		}
	}
	if len(pending) == 0 {
		return
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			return
		case event := <-sub.C:
			if pending[event.DeviceID] {
				delete(pending, event.DeviceID)
				if len(pending) == 0 {
					return
				}
			}
		}
	}
}

// syncRemotePoller runs the remote-state poller only while mpris.update has
// an audience; pollRemoteStates keeps its own guard against racing unsubscribes.
func (p *MPRISPlugin) syncRemotePoller() {
	started := false
	p.mu.Lock()
	if p.bus.HasExplicitSubscribers(events.TypeMprisUpdate) {
		if p.remotePollCancel == nil {
			ctx, cancel := context.WithCancel(p.watchCtx)
			p.remotePollCancel = cancel
			started = true
			go p.runRemoteStatePoller(ctx)
		}
	} else if p.remotePollCancel != nil {
		p.remotePollCancel()
		p.remotePollCancel = nil
	}
	p.mu.Unlock()
	if started {
		p.requestMissingRemoteStates()
	}
}

// runRemoteStatePoller re-requests now-playing while watched; responses
// republish only on real change, catching clients that mount mid-track.
func (p *MPRISPlugin) runRemoteStatePoller(ctx context.Context) {
	ticker := time.NewTicker(remoteStatePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.pollRemoteStates()
		}
	}
}

// pollRemoteStates refreshes cached, actively-playing players; stopped ones
// go stale by design, and nothing is requested with no subscribers listening.
func (p *MPRISPlugin) pollRemoteStates() {
	if !p.bus.HasExplicitSubscribers(events.TypeMprisUpdate) {
		return
	}
	p.mu.RLock()
	type target struct {
		dev    device.Peer
		player string
	}
	var targets []target
	for id, dev := range p.devices {
		if !dev.IsConnected() {
			continue
		}
		state := p.remoteStates[id]
		if state == nil || state.Player == "" || !state.IsPlaying {
			continue
		}
		targets = append(targets, target{dev: dev, player: state.Player})
	}
	p.mu.RUnlock()

	for _, t := range targets {
		if err := p.requestPlayerStatus(t.dev, t.player); err != nil {
			p.logger.Debug("mpris: state poll request failed", log.Error(err))
		}
	}
}

// MediaSummary implements plugin.MediaSupplier for device summaries.
func (p *MPRISPlugin) MediaSummary(deviceID string) (any, time.Duration, bool) {
	st := p.RemoteState(deviceID)
	if st == nil {
		return nil, 0, false
	}
	return st, p.RemoteStateAge(deviceID), true
}

// Replay implements plugin.Replayer, returning a recent NowPlaying update if fresh.
func (p *MPRISPlugin) Replay(deviceID string) []events.Event {
	if p.RemoteStateAge(deviceID) >= 10*time.Second {
		return nil
	}
	st := p.RemoteState(deviceID)
	if st == nil {
		return nil
	}
	return []events.Event{{
		Type:      events.TypeMprisUpdate,
		DeviceID:  deviceID,
		Timestamp: time.Now().UTC(),
		Payload:   st,
	}}
}
