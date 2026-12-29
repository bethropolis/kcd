package mpris

import (
	"context"
	"crypto/tls"
	"io"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/transport"
	"github.com/godbus/dbus/v5"
)

var _ plugin.Plugin = (*MPRISPlugin)(nil)
var _ io.Closer = (*MPRISPlugin)(nil)

type trackedPlayer struct {
	busName     string
	uniqueName  string
	displayName string
	shortName   string
}

type MPRISPlugin struct {
	sidechannel transport.SidechannelOptions
	tlsConfig   *tls.Config
	logger      log.Logger
	bus         *events.Bus
	mu          sync.RWMutex
	devices     map[string]device.Peer
	dbus        *dbus.Conn
	nativeMedia nativeMediaBackend

	watchCancel     context.CancelFunc
	watchCtx        context.Context
	watching        bool
	telephonyCancel context.CancelFunc

	// mprisCfg gates the position poller, which exists only while a local
	// player IsPlaying; pollGen keeps a self-stopping poller from clearing
	// its successor's handle.
	mprisCfg   config.MPRISConfig
	pollCancel context.CancelFunc
	pollGen    uint64

	// remotePollCancel stops the remote-state poller; nil means not running.
	remotePollCancel context.CancelFunc

	// reconcileCh nudges re-listing to heal drift, buffered-1 and non-blocking
	// so bursts coalesce. Event-driven only, no timers.
	reconcileCh chan struct{}

	players          map[string]*trackedPlayer
	lastTracks       map[string]trackIdentity
	lastStates       map[string]*NowPlaying
	artRequests      map[string]time.Time
	remoteStates     map[string]*NowPlaying            // deviceID → last known state
	remoteStateTimes map[string]time.Time              // deviceID → when state was last updated
	positionTrackers map[string]*remotePositionTracker // deviceID → position extrapolation
	staleTimers      map[string]*time.Timer            // deviceID → stale-state expiry
	staleGen         map[string]uint64                 // deviceID → expiry generation
	// remoteLists records a non-nil playerList response, including an empty
	// one, so reconnect discovery stops retrying once the phone has answered.
	remoteLists map[string]bool
	// discoveryCancel owns the bounded player-list retry for one connection.
	discoveryCancel map[string]context.CancelFunc

	pauseMusic        bool
	callPausedPlayers []string // names of local players paused during a call

	artCache *ArtCache
	// artReceiveSem bounds concurrent inbound album-art receives.
	artReceiveSem chan struct{}
}

type trackIdentity struct {
	rawArtUrl string
}

type remotePositionTracker struct {
	lastPosition   int64
	lastPositionAt time.Time
	playing        bool
}

func NewMPRISPlugin(tlsConfig *tls.Config, bus *events.Bus, pauseMusic bool, mprisCfg config.MPRISConfig, logger log.Logger, cacheDirs ...string) *MPRISPlugin {
	return NewMPRISPluginWithOptions(tlsConfig, bus, pauseMusic, mprisCfg, logger, transport.SidechannelOptions{}, cacheDirs...)
}

// NewMPRISPluginWithOptions creates an MPRIS plugin with configured side-channel limits.
func NewMPRISPluginWithOptions(tlsConfig *tls.Config, bus *events.Bus, pauseMusic bool, mprisCfg config.MPRISConfig, logger log.Logger, sidechannel transport.SidechannelOptions, cacheDirs ...string) *MPRISPlugin {
	dbusConn, err := dbus.ConnectSessionBus()
	if err != nil {
		logger.Warn("mpris: failed to connect to D-Bus session bus", log.Error(err))
		dbusConn = nil
	} else {
		logger.Info("mpris: connected to D-Bus session bus")
	}

	p := &MPRISPlugin{
		sidechannel:       sidechannel,
		tlsConfig:         tlsConfig,
		logger:            logger.With(log.String("plugin", "mpris")),
		bus:               bus,
		dbus:              dbusConn,
		pauseMusic:        pauseMusic,
		devices:           make(map[string]device.Peer),
		players:           make(map[string]*trackedPlayer),
		lastTracks:        make(map[string]trackIdentity),
		lastStates:        make(map[string]*NowPlaying),
		artRequests:       make(map[string]time.Time),
		remoteStates:      make(map[string]*NowPlaying),
		remoteStateTimes:  make(map[string]time.Time),
		positionTrackers:  make(map[string]*remotePositionTracker),
		staleTimers:       make(map[string]*time.Timer),
		staleGen:          make(map[string]uint64),
		remoteLists:       make(map[string]bool),
		discoveryCancel:   make(map[string]context.CancelFunc),
		callPausedPlayers: make([]string, 0),
		artCache:          NewArtCache(logger, cacheDirs...),
		artReceiveSem:     make(chan struct{}, 2),
		reconcileCh:       make(chan struct{}, 1),
		mprisCfg:          mprisCfg,
	}
	p.nativeMedia = newNativeMediaBackend()

	// Devices are registered lazily as packets arrive.
	watchCtx, cancel := context.WithCancel(context.Background())
	p.watchCtx = watchCtx
	p.watchCancel = cancel
	p.watching = true
	p.startWatcher(watchCtx)
	// The remote poller follows the audience: started on first subscriber,
	// stopped on last unsubscribe, so the ticker never runs unobserved.
	// bus is optional (tests and headless runs pass nil); every other path
	// already guards on it.
	if p.bus != nil {
		p.bus.OnSubscriberChange(p.syncRemotePoller)
		p.syncRemotePoller()
	}

	if p.pauseMusic && (p.dbusConn() != nil || p.nativeMedia != nil) && bus != nil {
		telephonyCtx, telephonyCancel := context.WithCancel(context.Background())
		p.telephonyCancel = telephonyCancel
		go p.watchTelephony(telephonyCtx)
	}

	return p
}

func (p *MPRISPlugin) Name() string           { return "MPRIS" }
func (p *MPRISPlugin) Timeout() time.Duration { return 5 * time.Second }

// requestReconcile asks the D-Bus watcher loop to re-list player names
// and heal any drift. Non-blocking: a pending request already covers us.
func (p *MPRISPlugin) requestReconcile() {
	select {
	case p.reconcileCh <- struct{}{}:
	default:
	}
}

// RequestReconcile is the exported hook for daemon IPC routes (e.g. the
// remote-state listing) so user-initiated queries heal drift too.
func (p *MPRISPlugin) RequestReconcile() { p.requestReconcile() }
func (p *MPRISPlugin) IncomingTypes() []string {
	return []string{"kdeconnect.mpris", "kdeconnect.mpris.request"}
}
func (p *MPRISPlugin) OutgoingTypes() []string {
	return []string{"kdeconnect.mpris", "kdeconnect.mpris.request"}
}

func (p *MPRISPlugin) OnConnect(dev device.Peer) {
	p.mu.Lock()
	p.devices[dev.ID()] = dev
	p.mu.Unlock()
	p.logger.Info("mpris: device connected, requesting player list", log.String("device_id", dev.ID()))
	p.requestReconcile()

	p.mu.Lock()
	// Register before the first packet arrives so local player updates and
	// broadcasts reach the device immediately, not after its first reply.
	p.devices[dev.ID()] = dev
	if cancel := p.discoveryCancel[dev.ID()]; cancel != nil {
		cancel()
	}
	// Keep the last state for a bounded grace period so watchers do not
	// flicker to local media during a reconnect. The discovery gate ignores
	// stale state, and a fresh update clears it.
	delete(p.remoteLists, dev.ID())
	delete(p.positionTrackers, dev.ID())
	base := p.watchCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	p.discoveryCancel[dev.ID()] = cancel
	p.mu.Unlock()

	if p.nativeMedia != nil {
		go p.refreshNativePlayers(p.watchCtx)
	}
	go p.requestPlayerListUntilReady(ctx, dev)
}

func (p *MPRISPlugin) OnDisconnect(dev device.Peer) {
	id := dev.ID()
	var stale *NowPlaying
	p.mu.Lock()
	if cancel := p.discoveryCancel[id]; cancel != nil {
		cancel()
		delete(p.discoveryCancel, id)
	}
	delete(p.devices, id)
	delete(p.remoteLists, id)
	delete(p.positionTrackers, id)
	if state := p.remoteStates[id]; state != nil {
		cp := state.DeepCopy()
		cp.Stale = true
		// A stale copy must carry a loadable art path or none at all; the raw
		// kdeconnect:/ placeholder is not a file URL and breaks client images.
		cp.AlbumArtUrl = p.resolveArtURL(cp.AlbumArtUrl)
		markArtPending(cp)
		p.remoteStates[id] = cp
		p.startStaleTimerLocked(id)
		stale = cp.DeepCopy()
	}
	p.mu.Unlock()

	if stale != nil && p.bus != nil {
		p.bus.Publish(events.TypeMprisUpdate, id, stale)
	}
}

// startStaleTimerLocked schedules expiry of the retained state. The timer
// identity check prevents an older timer from deleting a newer stale state.
func (p *MPRISPlugin) startStaleTimerLocked(id string) {
	if p.staleTimers == nil {
		p.staleTimers = make(map[string]*time.Timer)
	}
	if p.staleGen == nil {
		p.staleGen = make(map[string]uint64)
	}
	if timer := p.staleTimers[id]; timer != nil {
		timer.Stop()
	}
	p.staleGen[id]++
	gen := p.staleGen[id]
	p.staleTimers[id] = time.AfterFunc(remoteStateStaleGrace, func() {
		p.expireRemoteState(id, gen)
	})
}

func (p *MPRISPlugin) expireRemoteState(id string, gen uint64) {
	p.mu.Lock()
	if p.staleGen[id] != gen {
		p.mu.Unlock()
		return
	}
	delete(p.staleGen, id)
	delete(p.staleTimers, id)
	delete(p.remoteStates, id)
	delete(p.remoteStateTimes, id)
	delete(p.positionTrackers, id)
	p.mu.Unlock()

	if p.bus != nil {
		// Empty player + stale tells clients to drop the retained track now
		// that the grace period has elapsed.
		p.bus.Publish(events.TypeMprisUpdate, id, &NowPlaying{Stale: true})
	}
}

func (p *MPRISPlugin) clearStaleLocked(id string) {
	if timer := p.staleTimers[id]; timer != nil {
		timer.Stop()
		delete(p.staleTimers, id)
	}
	if p.staleGen != nil {
		p.staleGen[id]++
	}
	if state := p.remoteStates[id]; state != nil {
		state.Stale = false
	}
}

// Close stops the D-Bus watcher, telephony watcher and pollers so no callback
// runs after daemon shutdown.
// dbusConn returns the current D-Bus connection. The watcher swaps it on
// reconnect, so readers must go through here (under mu) rather than the
// field directly.
func (p *MPRISPlugin) dbusConn() *dbus.Conn {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.dbus
}

func (p *MPRISPlugin) Close() error {
	if p.watchCancel != nil {
		p.watchCancel()
	}
	if p.telephonyCancel != nil {
		p.telephonyCancel()
		p.telephonyCancel = nil
	}
	p.mu.Lock()
	p.stopPlayingPollerLocked()
	if p.remotePollCancel != nil {
		p.remotePollCancel()
		p.remotePollCancel = nil
	}
	for id, timer := range p.staleTimers {
		timer.Stop()
		delete(p.staleTimers, id)
	}
	// Invalidate a callback that already passed the timer check.
	for id := range p.staleGen {
		p.staleGen[id]++
	}
	for id, cancel := range p.discoveryCancel {
		cancel()
		delete(p.discoveryCancel, id)
	}
	p.mu.Unlock()
	if conn := p.dbusConn(); conn != nil {
		return conn.Close()
	}
	return nil
}
