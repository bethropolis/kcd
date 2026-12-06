package mpris

import "time"

type MPRISRequest struct {
	// Request fields
	RequestPlayerList bool `json:"requestPlayerList,omitempty"`
	RequestNowPlaying bool `json:"requestNowPlaying,omitempty"`
	RequestVolume     bool `json:"requestVolume,omitempty"`

	// Action fields
	Player        string `json:"player,omitempty"`
	Action        string `json:"action,omitempty"`
	SetVolume     *int   `json:"setVolume,omitempty"`
	Seek          *int64 `json:"Seek,omitempty"`
	SetPosition   *int64 `json:"SetPosition,omitempty"`
	SetShuffle    *bool  `json:"setShuffle,omitempty"`
	SetLoopStatus string `json:"setLoopStatus,omitempty"`

	// Album art
	AlbumArtUrl string `json:"albumArtUrl,omitempty"`

	// Set when this packet carries album art bytes over a side channel.
	TransferringAlbumArt bool `json:"transferringAlbumArt,omitempty"`

	// Player list from remote device
	PlayerList []string `json:"playerList,omitempty"`

	// NowPlaying fields — populated when phone sends state update
	Title          string `json:"title,omitempty"`
	Artist         string `json:"artist,omitempty"`
	Album          string `json:"album,omitempty"`
	Url            string `json:"url,omitempty"`
	Length         int64  `json:"length,omitempty"`
	Pos            int64  `json:"pos,omitempty"`
	IsPlaying      bool   `json:"isPlaying,omitempty"`
	Volume         int    `json:"volume,omitempty"`
	CanControl     bool   `json:"canControl,omitempty"`
	CanGoNext      bool   `json:"canGoNext,omitempty"`
	CanGoPrevious  bool   `json:"canGoPrevious,omitempty"`
	CanPause       bool   `json:"canPause,omitempty"`
	CanPlay        bool   `json:"canPlay,omitempty"`
	CanSeek        bool   `json:"canSeek,omitempty"`
	PlaybackStatus string `json:"playbackStatus,omitempty"`
	Shuffle        *bool  `json:"shuffle,omitempty"`
	LoopStatus     string `json:"loopStatus,omitempty"`
}

type NowPlaying struct {
	Player      string `json:"player"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	AlbumArtUrl string `json:"albumArtUrl"`
	ArtPending  bool   `json:"artPending,omitempty"`
	Url         string `json:"url,omitempty"`
	Length      int64  `json:"length"`
	Pos         int64  `json:"pos"`
	// PosAnchorMs is the Unix-millis wall time of the Pos sample; live position
	// is Pos + (nowMs - PosAnchorMs) while playing, frozen otherwise.
	PosAnchorMs    int64  `json:"posAnchorMs,omitempty"`
	IsPlaying      bool   `json:"isPlaying"`
	Volume         int    `json:"volume"`
	CanControl     bool   `json:"canControl"`
	CanGoNext      bool   `json:"canGoNext"`
	CanGoPrevious  bool   `json:"canGoPrevious"`
	CanPause       bool   `json:"canPause"`
	CanPlay        bool   `json:"canPlay"`
	CanSeek        bool   `json:"canSeek"`
	PlaybackStatus string `json:"playbackStatus"`
	// Stale marks a retained remote state during a short transport outage.
	// Fresh updates clear it; clients can keep displaying the last track
	// without pretending the phone is still reachable.
	Stale      bool   `json:"stale,omitempty"`
	Shuffle    *bool  `json:"shuffle,omitempty"`
	LoopStatus string `json:"loopStatus,omitempty"`
	trackID    string
}

// DeepCopy returns a fully independent copy of NowPlaying; pointer fields
// are deep-copied to prevent shared-memory races with the cache.
func (p *NowPlaying) DeepCopy() *NowPlaying {
	if p == nil {
		return nil
	}
	cp := *p
	if p.Shuffle != nil {
		s := *p.Shuffle
		cp.Shuffle = &s
	}
	return &cp
}

type DebugPlayerInfo struct {
	DisplayName    string `json:"displayName"`
	BusName        string `json:"busName"`
	ShortName      string `json:"shortName"`
	Title          string `json:"title"`
	Artist         string `json:"artist"`
	Album          string `json:"album"`
	PlaybackStatus string `json:"playbackStatus"`
	IsPlaying      bool   `json:"isPlaying"`
	Volume         int    `json:"volume,omitempty"`
	Pos            int64  `json:"pos"`
	// PosAnchorMs mirrors NowPlaying.PosAnchorMs: the wall-clock time the
	// cached Pos was last broadcast, for client-side extrapolation.
	PosAnchorMs   int64  `json:"posAnchorMs,omitempty"`
	Length        int64  `json:"length"`
	AlbumArtUrl   string `json:"albumArtUrl"`
	CanSeek       bool   `json:"canSeek"`
	CanGoNext     bool   `json:"canGoNext"`
	CanGoPrevious bool   `json:"canGoPrevious"`
	CanPlay       bool   `json:"canPlay"`
	CanPause      bool   `json:"canPause"`
	Error         string `json:"error,omitempty"`
}

type DebugStatus struct {
	WatcherRunning bool              `json:"watcherRunning"`
	DeviceCount    int               `json:"deviceCount"`
	Players        []DebugPlayerInfo `json:"players"`
	PlayerMappings map[string]string `json:"playerMappings"`
}

// remoteStatePollInterval paces now-playing re-requests so clients stay
// pure-push: fresh state within one interval, no client-side polling.
const remoteStatePollInterval = 5 * time.Second

// remoteStateStaleGrace keeps the last track visible across a short Bluetooth
// reconnect, then expires it so a dead session cannot masquerade as live.
var remoteStateStaleGrace = 30 * time.Second
