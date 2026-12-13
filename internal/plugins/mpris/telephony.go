package mpris

import (
	"context"
	"errors"
	"time"

	"github.com/bethropolis/kcd/internal/events"
)

// watchTelephony subscribes to telephony events and pauses/resumes
// local MPRIS players when calls start/end.
func (p *MPRISPlugin) watchTelephony(ctx context.Context) {
	sub := p.bus.Subscribe(events.DefaultSubscriberCap,
		events.TypeTelephonyRinging,
		events.TypeTelephonyTalking,
		events.TypeTelephonyCanceled)
	defer sub.Close()

	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-sub.C:
			p.handleTelephonyEvent(ev)
		}
	}
}

func (p *MPRISPlugin) handleTelephonyEvent(ev events.Event) {
	switch ev.Type {
	case events.TypeTelephonyRinging, events.TypeTelephonyTalking:
		p.pauseAllPlayers()
	case events.TypeTelephonyCanceled:
		p.resumePausedPlayers()
	}
}

// pauseAllPlayers pauses every currently-playing local player, once per call:
// repeats are no-ops while callPausedPlayers is non-empty.
func (p *MPRISPlugin) pauseAllPlayers() {
	p.mu.Lock()
	alreadyPaused := len(p.callPausedPlayers) > 0
	p.mu.Unlock()
	if alreadyPaused {
		return // already paused for an active call
	}
	if p.nativeMedia != nil {
		p.refreshNativePlayers(p.watchCtx)
	}
	p.mu.RLock()
	players := make(map[string]*trackedPlayer, len(p.players))
	for name, pl := range p.players {
		copy := *pl
		players[name] = &copy
	}
	p.mu.RUnlock()
	var paused []string
	for name, pl := range players {
		state, err := p.playerState(name)
		if err != nil {
			continue
		}
		if !state.IsPlaying {
			continue
		}
		if err := p.pauseLocalPlayer(name, pl); err == nil {
			paused = append(paused, name)
		}
	}
	p.mu.Lock()
	p.callPausedPlayers = append(p.callPausedPlayers, paused...)
	p.mu.Unlock()
}

// resumePausedPlayers resumes every player that was paused by pauseAllPlayers.
func (p *MPRISPlugin) resumePausedPlayers() {
	p.mu.Lock()
	players := append([]string(nil), p.callPausedPlayers...)
	p.callPausedPlayers = p.callPausedPlayers[:0]
	p.mu.Unlock()
	for _, name := range players {
		p.handleAction(name, "Play", nil, nil, nil, nil, "")
	}
}

func (p *MPRISPlugin) pauseLocalPlayer(name string, player *trackedPlayer) error {
	if player.busName != "" {
		conn := p.dbusConn()
		if conn == nil {
			return errors.New("mpris: D-Bus unavailable for local player")
		}
		return dbusCall(conn.Object(player.busName, "/org/mpris/MediaPlayer2"),
			"org.mpris.MediaPlayer2.Player.Pause").Err
	}
	if p.nativeMedia == nil {
		return errors.New("mpris: no native backend for local player")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return p.nativeMedia.Action(ctx, name, "Pause", nil, nil, nil, nil, "")
}
