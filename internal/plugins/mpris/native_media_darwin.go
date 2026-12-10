//go:build darwin

package mpris

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/sysexec"
)

const nativeMediaStateScript = `function run(argv) {
  const music = Application(argv[0]);
  const playback = String(music.playerState());
  let title = "", artist = "", album = "", duration = 0;
  if (playback !== "stopped") {
    const track = music.currentTrack();
    title = String(track.name() || "");
    artist = String(track.artist() || "");
    album = String(track.album() || "");
    duration = Number(track.duration() || 0);
  }
  return JSON.stringify({running:true, playback:playback, title:title, artist:artist,
    album:album, duration:duration, position:Number(music.playerPosition() || 0),
    volume:Number(music.soundVolume())});
}`

const nativeMediaActionScript = `function run(argv) {
  const music = Application(argv[0]);
  let index = 1;
  while (index < argv.length) {
    const action = argv[index++];
    if (action === "Play") music.play();
    else if (action === "Pause") music.pause();
    else if (action === "PlayPause") music.playpause();
    else if (action === "Next") music.nextTrack();
    else if (action === "Previous") music.previousTrack();
    else if (action === "Stop") music.stop();
    else if (action === "Seek") {
      music.playerPosition.set(Math.max(0, Number(music.playerPosition()) + Number(argv[index++]) / 1000));
    } else if (action === "SetPosition") {
      music.playerPosition.set(Math.max(0, Number(argv[index++]) / 1000));
    } else if (action === "SetVolume") {
      music.soundVolume.set(Math.max(0, Math.min(100, Number(argv[index++]))));
    } else if (action === "SetShuffle") {
      music.shuffleEnabled.set(argv[index++] === "true");
    } else if (action === "SetLoopStatus") {
      music.songRepeat.set(argv[index++]);
    } else throw new Error("Unsupported Music action: " + action);
  }
  return "ok";
}`

type nativeMediaRunner func(context.Context, string, ...string) ([]byte, error)

type darwinMediaBackend struct{ run nativeMediaRunner }

const nativeMediaCommandTimeout = 3 * time.Second

func (b *darwinMediaBackend) runScript(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, nativeMediaCommandTimeout)
	defer cancel()
	return b.run(ctx, "osascript", args...)
}

type nativeMusicState struct {
	Playback string  `json:"playback"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Duration float64 `json:"duration"`
	Position float64 `json:"position"`
	Volume   int     `json:"volume"`
}

func newNativeMediaBackend() nativeMediaBackend {
	return &darwinMediaBackend{run: sysexec.Run}
}

func (b *darwinMediaBackend) Players(ctx context.Context) ([]string, error) {
	output, err := b.run(ctx, "pgrep", "-x", "Music")
	if err != nil {
		if strings.TrimSpace(string(output)) == "" {
			return []string{}, nil
		}
		return nil, fmt.Errorf("mpris: query running Music app: %w", err)
	}
	if strings.TrimSpace(string(output)) == "" {
		return []string{}, nil
	}
	return []string{"Music"}, nil
}

func (b *darwinMediaBackend) State(ctx context.Context, player string) (*NowPlaying, error) {
	if player != "Music" {
		return nil, fmt.Errorf("mpris: unsupported macOS player %q", player)
	}
	if err := b.ensureRunning(ctx); err != nil {
		return nil, err
	}
	output, err := b.runScript(ctx, "-l", "JavaScript", "-e", nativeMediaStateScript, "--", player)
	if err != nil {
		return nil, fmt.Errorf("mpris: query Music state: %w", err)
	}
	var current nativeMusicState
	if err := json.Unmarshal(output, &current); err != nil {
		return nil, fmt.Errorf("mpris: decode Music state: %w", err)
	}
	status := musicPlaybackStatus(current.Playback)
	length := int64(current.Duration * 1000)
	position := int64(current.Position * 1000)
	return &NowPlaying{
		Player:         player,
		Title:          current.Title,
		Artist:         current.Artist,
		Album:          current.Album,
		Length:         length,
		Pos:            position,
		PosAnchorMs:    time.Now().UnixMilli(),
		IsPlaying:      status == "Playing",
		Volume:         current.Volume,
		CanControl:     true,
		CanGoNext:      true,
		CanGoPrevious:  true,
		CanPause:       status == "Playing",
		CanPlay:        status != "Playing",
		CanSeek:        length > 0,
		PlaybackStatus: status,
	}, nil
}

func (b *darwinMediaBackend) Action(ctx context.Context, player, action string, seek, setPos *int64, volume *int, shuffle *bool, loopStatus string) error {
	if player != "Music" {
		return fmt.Errorf("mpris: unsupported macOS player %q", player)
	}
	if err := b.ensureRunning(ctx); err != nil {
		return err
	}
	args := []string{"-l", "JavaScript", "-e", nativeMediaActionScript, "--", player}
	if action != "" {
		args = append(args, action)
	}
	if setPos != nil {
		args = append(args, "SetPosition", strconv.FormatInt(*setPos, 10))
	} else if seek != nil {
		args = append(args, "Seek", strconv.FormatInt(*seek, 10))
	}
	if volume != nil {
		args = append(args, "SetVolume", strconv.Itoa(*volume))
	}
	if shuffle != nil {
		args = append(args, "SetShuffle", strconv.FormatBool(*shuffle))
	}
	if loopStatus != "" {
		mapped, ok := mapMusicLoopStatus(loopStatus)
		if !ok {
			return fmt.Errorf("mpris: unsupported Music loop status %q", loopStatus)
		}
		args = append(args, "SetLoopStatus", mapped)
	}
	if action == "" && seek == nil && setPos == nil && volume == nil && shuffle == nil && loopStatus == "" {
		return errors.New("mpris: empty Music action")
	}
	if _, err := b.runScript(ctx, args...); err != nil {
		return fmt.Errorf("mpris: control Music: %w", err)
	}
	return nil
}

func (b *darwinMediaBackend) ensureRunning(ctx context.Context) error {
	output, err := b.run(ctx, "pgrep", "-x", "Music")
	if err != nil || strings.TrimSpace(string(output)) == "" {
		return errors.New("mpris: Music is not running")
	}
	return nil
}

func mapMusicLoopStatus(status string) (string, bool) {
	switch strings.ToLower(status) {
	case "none", "off":
		return "off", true
	case "track", "one":
		return "one", true
	case "playlist", "all":
		return "all", true
	default:
		return "", false
	}
}

func musicPlaybackStatus(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if strings.HasSuffix(value, ".playing") || value == "playing" || value == "fast forwarding" || value == "rewinding" {
		return "Playing"
	}
	if strings.HasSuffix(value, ".paused") || value == "paused" {
		return "Paused"
	}
	return "Stopped"
}
