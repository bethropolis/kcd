package mpris

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

func (p *MPRISPlugin) playerState(playerName string) (*NowPlaying, error) {
	pl := p.resolvePlayer(playerName)
	if pl == nil {
		if p.nativeMedia != nil && playerName == "Music" {
			return p.nativePlayerState(playerName)
		}
		return nil, fmt.Errorf("mpris: cannot resolve player %q", playerName)
	}
	if pl.busName == "" && p.nativeMedia != nil {
		return p.nativePlayerState(pl.displayName)
	}
	return p.playerStateDBus(pl.busName, playerName)
}

func (p *MPRISPlugin) nativePlayerState(player string) (*NowPlaying, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return p.nativeMedia.State(ctx, player)
}

func (p *MPRISPlugin) playerStateDBus(busName, playerName string) (*NowPlaying, error) {
	conn := p.dbusConn()
	if conn == nil {
		return nil, fmt.Errorf("mpris: dbus unavailable")
	}
	obj := conn.Object(busName, "/org/mpris/MediaPlayer2")

	var props map[string]dbus.Variant
	if err := dbusCall(obj, "org.freedesktop.DBus.Properties.GetAll", "org.mpris.MediaPlayer2.Player").Store(&props); err != nil {
		return nil, fmt.Errorf("get properties: %w", err)
	}

	return buildNowPlaying(props, playerName), nil
}

func buildNowPlaying(props map[string]dbus.Variant, playerName string) *NowPlaying {
	np := &NowPlaying{
		Player:     playerName,
		CanControl: true,
		Volume:     -1,
	}

	if status, ok := variantString(props, "PlaybackStatus"); ok {
		np.PlaybackStatus = status
		np.IsPlaying = np.PlaybackStatus == "Playing"
	}

	if volume, ok := variantFloat(props, "Volume"); ok {
		np.Volume = int(volume * 100)
	}

	if position, ok := variantInt(props, "Position"); ok {
		np.Pos = position / 1000
	}

	if shuffle, ok := variantBool(props, "Shuffle"); ok {
		np.Shuffle = &shuffle
	}

	if loopStatus, ok := variantString(props, "LoopStatus"); ok {
		np.LoopStatus = loopStatus
	}

	if canSeek, ok := variantBool(props, "CanSeek"); ok {
		np.CanSeek = canSeek
	}

	if canGoNext, ok := variantBool(props, "CanGoNext"); ok {
		np.CanGoNext = canGoNext
	}

	if canGoPrevious, ok := variantBool(props, "CanGoPrevious"); ok {
		np.CanGoPrevious = canGoPrevious
	}

	if canPause, ok := variantBool(props, "CanPause"); ok {
		np.CanPause = canPause
	}

	if canPlay, ok := variantBool(props, "CanPlay"); ok {
		np.CanPlay = canPlay
	}

	if v, ok := props["Metadata"]; ok {
		if meta, ok := v.Value().(map[string]dbus.Variant); ok {
			fillMetadataFromMap(np, meta)
		}
	}

	return np
}

func fillMetadataFromMap(np *NowPlaying, meta map[string]dbus.Variant) {
	if trackID, ok := meta["mpris:trackid"]; ok {
		switch value := trackID.Value().(type) {
		case dbus.ObjectPath:
			np.trackID = string(value)
		case string:
			np.trackID = value
		}
	}
	if title, ok := variantString(meta, "xesam:title"); ok {
		np.Title = title
	}
	if av, ok := meta["xesam:artist"]; ok {
		if artists, ok := av.Value().([]string); ok {
			np.Artist = strings.Join(artists, ", ")
		}
	}
	if album, ok := variantString(meta, "xesam:album"); ok {
		np.Album = album
	}
	if artURL, ok := variantString(meta, "mpris:artUrl"); ok {
		np.AlbumArtUrl = artURL
	}
	if length, ok := variantInt(meta, "mpris:length"); ok {
		np.Length = length / 1000
	}
	if uv, ok := meta["xesam:url"]; ok {
		if trackUrl, ok := uv.Value().(string); ok {
			np.Url = trackUrl
			if np.Title == "" && strings.HasPrefix(trackUrl, "file://") {
				if unescaped, err := url.PathUnescape(strings.TrimPrefix(trackUrl, "file://")); err == nil {
					np.Title = filepath.Base(unescaped)
					if np.Album == "" {
						np.Album = filepath.Base(filepath.Dir(unescaped))
					}
				}
			}
		}
	}

	if np.Title == "" {
		np.Title = "Unknown Media"
	}
}

func fillChangedProps(np *NowPlaying, changed map[string]dbus.Variant) bool {
	somethingChanged := false

	if metaV, ok := changed["Metadata"]; ok {
		if meta, ok := metaV.Value().(map[string]dbus.Variant); ok {
			fillMetadataFromMap(np, meta)
			somethingChanged = true
		}
	}

	if status, ok := variantString(changed, "PlaybackStatus"); ok {
		np.PlaybackStatus = status
		np.IsPlaying = np.PlaybackStatus == "Playing"
		somethingChanged = true
	}

	if volume, ok := variantFloat(changed, "Volume"); ok {
		np.Volume = int(volume * 100)
		somethingChanged = true
	}

	if canPlay, ok := variantBool(changed, "CanPlay"); ok {
		np.CanPlay = canPlay
		somethingChanged = true
	}
	if canPause, ok := variantBool(changed, "CanPause"); ok {
		np.CanPause = canPause
		somethingChanged = true
	}
	if canGoNext, ok := variantBool(changed, "CanGoNext"); ok {
		np.CanGoNext = canGoNext
		somethingChanged = true
	}
	if canGoPrevious, ok := variantBool(changed, "CanGoPrevious"); ok {
		np.CanGoPrevious = canGoPrevious
		somethingChanged = true
	}
	if canSeek, ok := variantBool(changed, "CanSeek"); ok {
		np.CanSeek = canSeek
		somethingChanged = true
	}

	if loopStatus, ok := variantString(changed, "LoopStatus"); ok {
		np.LoopStatus = loopStatus
		somethingChanged = true
	}
	if shuffle, ok := variantBool(changed, "Shuffle"); ok {
		np.Shuffle = &shuffle
		somethingChanged = true
	}

	return somethingChanged
}

func (p *MPRISPlugin) queryPositionAndCanSeek(pl *trackedPlayer) (pos int64, canSeek bool) {
	conn := p.dbusConn()
	if conn == nil {
		return 0, false
	}
	obj := conn.Object(pl.busName, "/org/mpris/MediaPlayer2")

	var positionVariant dbus.Variant
	if err := dbusCall(obj, "org.freedesktop.DBus.Properties.Get", "org.mpris.MediaPlayer2.Player", "Position").Store(&positionVariant); err == nil {
		if position, ok := variantIntValue(positionVariant); ok {
			pos = position / 1000
		}
	}

	var seekable bool
	if err := dbusCall(obj, "org.freedesktop.DBus.Properties.Get", "org.mpris.MediaPlayer2.Player", "CanSeek").Store(&seekable); err == nil {
		canSeek = seekable
	}

	return
}
