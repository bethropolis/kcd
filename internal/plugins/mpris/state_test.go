package mpris

import (
	"encoding/json"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestBuildNowPlayingUsesUnknownVolumeWhenUnsupported(t *testing.T) {
	state := buildNowPlaying(map[string]dbus.Variant{
		"PlaybackStatus": dbus.MakeVariant("Paused"),
	}, "player")

	if state.Volume != -1 {
		t.Fatalf("unsupported volume = %d, want -1", state.Volume)
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) == "" {
		t.Fatal("expected serialized state")
	}
}

func TestBuildNowPlayingToleratesMismatchedVariantTypes(t *testing.T) {
	state := buildNowPlaying(map[string]dbus.Variant{
		"PlaybackStatus": dbus.MakeVariant(int64(3)), // not a string: ignored
		"Volume":         dbus.MakeVariant(uint64(1)),
		"Position":       dbus.MakeVariant(uint64(5_000_000)),
		"Shuffle":        dbus.MakeVariant("yes"), // not a bool: ignored
		"CanPlay":        {},
		"Metadata": dbus.MakeVariant(map[string]dbus.Variant{
			"xesam:title":   dbus.MakeVariant(int32(7)),
			"mpris:length":  dbus.MakeVariant(uint32(60_000_000)),
			"mpris:artUrl":  dbus.MakeVariant([]byte("x")),
			"xesam:artist":  dbus.MakeVariant("not-a-slice"),
			"mpris:trackid": {},
			"xesam:url":     {},
		}),
	}, "player")

	if state.Volume != 100 {
		t.Errorf("Volume = %d, want 100 from uint64(1)", state.Volume)
	}
	if state.Pos != 5000 {
		t.Errorf("Pos = %d, want 5000 from uint64 microseconds", state.Pos)
	}
	if state.Shuffle != nil {
		t.Errorf("Shuffle = %v, want nil for string variant", *state.Shuffle)
	}
	if state.Length != 60000 {
		t.Errorf("Length = %d, want 60000 from uint32 microseconds", state.Length)
	}
	if state.Title != "Unknown Media" {
		t.Errorf("Title = %q, want fallback for non-string title", state.Title)
	}
}

func TestFillChangedPropsToleratesMismatchedVariantTypes(t *testing.T) {
	np := &NowPlaying{Player: "player", Volume: -1}
	changed := fillChangedProps(np, map[string]dbus.Variant{
		"PlaybackStatus": {},
		"Volume":         dbus.MakeVariant(int32(1)),
		"CanPlay":        dbus.MakeVariant("true"),
		"Metadata":       dbus.MakeVariant("not-a-map"),
	})
	if np.Volume != 100 {
		t.Errorf("Volume = %d, want 100 from int32(1)", np.Volume)
	}
	if !changed {
		t.Error("volume change not reported")
	}
	if np.CanPlay {
		t.Error("CanPlay set from string variant")
	}
}

func TestBuildNowPlayingStoresTrackID(t *testing.T) {
	state := buildNowPlaying(map[string]dbus.Variant{
		"Metadata": dbus.MakeVariant(map[string]dbus.Variant{
			"mpris:trackid": dbus.MakeVariant(dbus.ObjectPath("/org/mpris/MediaPlayer2/Track/1")),
		}),
	}, "player")

	if state.trackID != "/org/mpris/MediaPlayer2/Track/1" {
		t.Fatalf("track ID = %q", state.trackID)
	}
}
