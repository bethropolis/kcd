package mpris

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func (p *MPRISPlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	p.mu.Lock()
	if _, exists := p.devices[dev.ID()]; !exists {
		p.devices[dev.ID()] = dev
	}
	p.mu.Unlock()

	var body MPRISRequest
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return err
	}

	switch pkt.Type {
	case "kdeconnect.mpris.request":
		if body.AlbumArtUrl != "" && strings.HasPrefix(body.AlbumArtUrl, "file://") {
			go p.sendAlbumArt(dev, body.Player, body.AlbumArtUrl)
			return nil
		}
	case "kdeconnect.mpris":
		// The phone responds to requestAlbumArt with a side-channel transfer.
		if body.TransferringAlbumArt && pkt.PayloadSize > 0 && pkt.PayloadTransferInfo != nil {
			info := *pkt.PayloadTransferInfo
			go p.receiveAlbumArt(ctx, dev, body.Player, body.AlbumArtUrl,
				pkt.PayloadSize, info)
			return nil
		}
	default:
		return nil
	}

	if pkt.Type == "kdeconnect.mpris.request" && body.RequestPlayerList {
		// The phone asks for truth: heal drift async first (the answer goes
		// from the current map), keeping Handle non-blocking per contract.
		p.requestReconcile()
		return p.sendPlayerList(dev)
	}

	// Incoming playerList: prune destroyed sessions, refresh the survivors.
	if pkt.Type == "kdeconnect.mpris" && body.PlayerList != nil {
		p.logger.Debug("mpris: received player list from remote", log.Strings("players", body.PlayerList))
		pruned := false
		p.mu.Lock()
		p.remoteLists[dev.ID()] = true
		if prev := p.remoteStates[dev.ID()]; prev != nil {
			inList := false
			for _, name := range body.PlayerList {
				if name == prev.Player {
					inList = true
					break
				}
			}
			if !inList {
				p.clearStaleLocked(dev.ID())
				delete(p.remoteStates, dev.ID())
				delete(p.remoteStateTimes, dev.ID())
				delete(p.positionTrackers, dev.ID())
				pruned = true
			}
		}
		p.mu.Unlock()

		if pruned && p.bus != nil {
			// The tracked player's session is gone — emit an empty update so
			// watchers fall back to "no media playing" for this device.
			p.bus.Publish(events.TypeMprisUpdate, dev.ID(), &NowPlaying{})
		}

		for _, player := range body.PlayerList {
			player := player
			go p.requestPlayerStatus(dev, player)
		}
		return nil
	}

	if body.Player == "" {
		return nil
	}

	if body.RequestNowPlaying || body.RequestVolume {
		go func() {
			if state, err := p.playerState(body.Player); err == nil {
				p.broadcast(state)
			}
		}()
		return nil
	}

	if pkt.Type == "kdeconnect.mpris.request" && (body.Action != "" || body.Seek != nil || body.SetPosition != nil || body.SetVolume != nil || body.SetShuffle != nil || body.SetLoopStatus != "") {
		go p.handleAction(body.Player, body.Action, body.Seek, body.SetPosition, body.SetVolume, body.SetShuffle, body.SetLoopStatus)
		return nil
	}
	if pkt.Type != "kdeconnect.mpris" {
		return nil
	}

	// Incoming NowPlaying state update from a remote device
	if body.Title != "" || body.Artist != "" || body.Album != "" || body.IsPlaying || body.PlaybackStatus != "" {
		artURL := body.AlbumArtUrl
		if !strings.HasPrefix(artURL, "kdeconnect:/") {
			artURL = ""
		}
		state := &NowPlaying{
			Player:         body.Player,
			Title:          body.Title,
			Artist:         body.Artist,
			Album:          body.Album,
			AlbumArtUrl:    artURL,
			Url:            body.Url,
			Length:         body.Length,
			Pos:            body.Pos,
			IsPlaying:      body.IsPlaying,
			Volume:         body.Volume,
			CanControl:     body.CanControl,
			CanGoNext:      body.CanGoNext,
			CanGoPrevious:  body.CanGoPrevious,
			CanPause:       body.CanPause,
			CanPlay:        body.CanPlay,
			CanSeek:        body.CanSeek,
			PlaybackStatus: normalizePlaybackStatus(body.PlaybackStatus, body.IsPlaying, hasMetadata(body)),
			Shuffle:        body.Shuffle,
			LoopStatus:     body.LoopStatus,
		}
		p.mu.Lock()
		p.clearStaleLocked(dev.ID())
		tracker, ok := p.positionTrackers[dev.ID()]
		if !ok {
			tracker = &remotePositionTracker{}
			p.positionTrackers[dev.ID()] = tracker
		}
		tracker.lastPosition = body.Pos
		tracker.lastPositionAt = time.Now()
		tracker.playing = body.IsPlaying
		state.PosAnchorMs = tracker.lastPositionAt.UnixMilli()
		shouldPublish := shouldPublishRemoteState(p.remoteStates[dev.ID()], state)
		p.remoteStates[dev.ID()] = state
		p.remoteStateTimes[dev.ID()] = time.Now()
		p.mu.Unlock()

		// Request art bytes for uncached kdeconnect:// URIs, resolving cached
		// art before publishing so watch clients get a loadable URL.
		if p.artCache != nil && p.artCache.Resolve(state.AlbumArtUrl) == "" {
			go p.requestAlbumArt(dev, state.Player, state.AlbumArtUrl)
		}
		if shouldPublish && p.bus != nil {
			pub := state.DeepCopy()
			if p.artCache != nil {
				if resolved := p.artCache.Resolve(pub.AlbumArtUrl); resolved != "" {
					pub.AlbumArtUrl = resolved
				} else if pub.AlbumArtUrl != "" && strings.HasPrefix(pub.AlbumArtUrl, "kdeconnect:") {
					// Art still downloading: publish empty URL with the pending
					// flag; the arrival re-publish carries file://.
					pub.AlbumArtUrl = ""
					pub.ArtPending = true
				}
			}
			p.bus.Publish(events.TypeMprisUpdate, dev.ID(), pub)
		}
		return nil
	}

	return nil
}

// Android's MprisReceiverPlugin sends isPlaying but not playbackStatus.
// Synthesize the field so clients and the CLI do not report every paused
// track as stopped. A packet with metadata but no playback flag is a paused
// (or otherwise loaded) session; no metadata means nothing is playing.
func normalizePlaybackStatus(status string, isPlaying bool, metadata bool) string {
	if status != "" {
		return status
	}
	if isPlaying {
		return "Playing"
	}
	if metadata {
		return "Paused"
	}
	return "Stopped"
}

func hasMetadata(body MPRISRequest) bool {
	return body.Title != "" || body.Artist != "" || body.Album != ""
}

func shouldPublishRemoteState(last, current *NowPlaying) bool {
	if last == nil {
		return true
	}
	return last.Player != current.Player ||
		last.Title != current.Title ||
		last.Artist != current.Artist ||
		last.Album != current.Album ||
		last.AlbumArtUrl != current.AlbumArtUrl ||
		last.PlaybackStatus != current.PlaybackStatus ||
		last.IsPlaying != current.IsPlaying ||
		last.Stale != current.Stale ||
		last.Volume != current.Volume
}
