//go:build darwin

package mpris

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDarwinMediaBackendReadsMusicState(t *testing.T) {
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "pgrep" {
			return []byte("1234\n"), nil
		}
		if name != "osascript" || args[0] != "-l" || args[1] != "JavaScript" {
			t.Fatalf("osascript invocation = %q %q", name, args)
		}
		return []byte(`{"running":true,"playback":"playing","title":"Track","artist":"Artist","album":"Album","duration":240,"position":31.25,"volume":63}`), nil
	}
	backend := &darwinMediaBackend{run: run}
	players, err := backend.Players(context.Background())
	if err != nil || !reflect.DeepEqual(players, []string{"Music"}) {
		t.Fatalf("Players() = %v, %v", players, err)
	}
	state, err := backend.State(context.Background(), "Music")
	if err != nil {
		t.Fatal(err)
	}
	if state.Title != "Track" || state.Pos != 31_250 || state.Length != 240_000 || state.Volume != 63 || !state.IsPlaying {
		t.Fatalf("Music state = %+v", state)
	}
}

func TestDarwinMediaBackendActionsStayInArgv(t *testing.T) {
	var gotArgs []string
	backend := &darwinMediaBackend{run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "pgrep" {
			return []byte("1234\n"), nil
		}
		if name != "osascript" {
			t.Fatalf("command = %q, want osascript", name)
		}
		gotArgs = append([]string(nil), args...)
		return nil, nil
	}}
	position, volume := int64(42_000), 74
	if err := backend.Action(context.Background(), "Music", "Pause", nil, &position, &volume, nil, ""); err != nil {
		t.Fatal(err)
	}
	joined, _ := json.Marshal(gotArgs)
	for _, value := range []string{"Pause", "SetPosition", "42000", "SetVolume", "74"} {
		if !strings.Contains(string(joined), value) {
			t.Errorf("osascript argv %s does not contain %q", joined, value)
		}
	}
	if strings.Contains(string(joined), "tell application") {
		t.Fatal("player input was interpolated into the AppleScript source")
	}
}

func TestMapMusicLoopStatus(t *testing.T) {
	for input, want := range map[string]string{"None": "off", "Track": "one", "Playlist": "all"} {
		got, ok := mapMusicLoopStatus(input)
		if !ok || got != want {
			t.Errorf("mapMusicLoopStatus(%q) = %q, %v; want %q", input, got, ok, want)
		}
	}
	if _, ok := mapMusicLoopStatus("Unsupported"); ok {
		t.Fatal("unsupported repeat state accepted")
	}
}

func TestMusicPlaybackStatus(t *testing.T) {
	for input, want := range map[string]string{
		"playing": "Playing", "Music.playerState.playing": "Playing",
		"fast forwarding": "Playing", "paused": "Paused",
		"Music.playerState.paused": "Paused", "stopped": "Stopped",
	} {
		if got := musicPlaybackStatus(input); got != want {
			t.Errorf("musicPlaybackStatus(%q) = %q, want %q", input, got, want)
		}
	}
}
