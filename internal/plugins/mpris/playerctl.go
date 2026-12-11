package mpris

import (
	"context"
	"fmt"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/godbus/dbus/v5"
)

const dbusTimeout = 500 * time.Millisecond

func dbusCall(obj dbus.BusObject, method string, args ...interface{}) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), dbusTimeout)
	defer cancel()
	return obj.CallWithContext(ctx, method, 0, args...)
}

func (p *MPRISPlugin) handleAction(player, action string, seek, setPos *int64, volume *int, shuffle *bool, loopStatus string) {
	pl := p.resolvePlayer(player)
	if pl == nil {
		if p.nativeMedia != nil && player == "Music" {
			p.handleNativeAction(player, action, seek, setPos, volume, shuffle, loopStatus)
			return
		}
		p.logger.Warn("mpris: cannot resolve player", log.String("player", player))
		return
	}
	if pl.busName == "" && p.nativeMedia != nil {
		p.handleNativeAction(pl.displayName, action, seek, setPos, volume, shuffle, loopStatus)
		return
	}
	conn := p.dbusConn()
	if conn == nil {
		p.logger.Warn("mpris: dbus unavailable", log.String("player", player))
		return
	}
	obj := conn.Object(pl.busName, "/org/mpris/MediaPlayer2")

	switch action {
	case "Play", "Pause", "PlayPause", "Next", "Previous", "Stop":
		if err := dbusCall(obj, "org.mpris.MediaPlayer2.Player."+action).Err; err != nil {
			p.logger.Warn("mpris: action failed", log.String("action", action), log.Error(err))
		}
	}

	if seek != nil {
		if err := dbusCall(obj, "org.mpris.MediaPlayer2.Player.Seek", *seek).Err; err != nil {
			p.logger.Warn("mpris: seek failed", log.Int64("offset", *seek), log.Error(err))
		}
	}

	if setPos != nil {
		state, err := p.playerState(player)
		if err != nil || state.trackID == "" {
			if err == nil {
				err = fmt.Errorf("track ID unavailable")
			}
			p.logger.Warn("mpris: setPosition unavailable", log.String("player", player), log.Error(err))
		} else if err := dbusCall(obj, "org.mpris.MediaPlayer2.Player.SetPosition", dbus.ObjectPath(state.trackID), (*setPos)*1000).Err; err != nil {
			p.logger.Warn("mpris: setPosition failed", log.Int64("target", *setPos), log.Error(err))
		}
	}

	if volume != nil {
		volF := float64(*volume) / 100.0
		if err := dbusCall(obj, "org.freedesktop.DBus.Properties.Set", "org.mpris.MediaPlayer2.Player", "Volume", dbus.MakeVariant(volF)).Err; err != nil {
			p.logger.Warn("mpris: setVolume failed", log.Float64("volume", volF), log.Error(err))
		}
	}

	if shuffle != nil {
		if err := dbusCall(obj, "org.freedesktop.DBus.Properties.Set", "org.mpris.MediaPlayer2.Player", "Shuffle", dbus.MakeVariant(*shuffle)).Err; err != nil {
			p.logger.Warn("mpris: setShuffle failed", log.Bool("shuffle", *shuffle), log.Error(err))
		}
	}

	if loopStatus != "" {
		if err := dbusCall(obj, "org.freedesktop.DBus.Properties.Set", "org.mpris.MediaPlayer2.Player", "LoopStatus", dbus.MakeVariant(loopStatus)).Err; err != nil {
			p.logger.Warn("mpris: setLoopStatus failed", log.String("loopStatus", loopStatus), log.Error(err))
		}
	}

	if state, err := p.playerState(player); err == nil {
		p.broadcast(state)
	}
}

func (p *MPRISPlugin) handleNativeAction(player, action string, seek, setPos *int64, volume *int, shuffle *bool, loopStatus string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := p.nativeMedia.Action(ctx, player, action, seek, setPos, volume, shuffle, loopStatus); err != nil {
		p.logger.Warn("mpris: native action failed", log.String("player", player), log.Error(err))
		return
	}
	if state, err := p.nativeMedia.State(ctx, player); err == nil {
		p.storeLocalState(player, state)
		p.broadcast(state)
	}
}
