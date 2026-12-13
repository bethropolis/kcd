package discovery

import (
	"context"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

// Broadcast ownership: pairing and reconnect share one loop without cancelling
// each other, so starts are reference-counted; it runs while any owner holds it.
const (
	OwnerPairing   = "pairing"
	OwnerReconnect = "reconnect"
)

// BroadcasterController manages the broadcast lifecycle — start/stop on demand.
// Starts in stopped state. Broadcast is only active while Start() is in effect.
type BroadcasterController struct {
	identityPacket *protocol.Packet
	port           int
	interval       time.Duration
	idleInterval   time.Duration
	shouldReduce   func() bool
	logger         log.Logger

	mu         sync.Mutex
	running    bool
	cancel     context.CancelFunc
	generation uint64
	// ownedCtx runs the owned loop, retained so a late browse starter can
	// attach to a running owner instead of waiting out the cycle.
	ownedCtx context.Context
	owners   map[string]struct{}
	resetCh  chan struct{}
	// browseStarter launches mDNS browsing on the owned context: both discovery
	// directions share one lifetime — pairing/reconnect only, never steady state.
	browseStarter func(ctx context.Context)
}

// defaultIdleInterval is the broadcast period with everything connected:
// quiet on battery, frequent enough that a roamed phone finds us in a minute.
const defaultIdleInterval = 60 * time.Second

// NewBroadcasterController creates a controller that starts in stopped state.
// port is the UDP discovery port broadcasts target (normally cfg.TCPPort).
func NewBroadcasterController(identity *protocol.Packet, port int, interval time.Duration, logger log.Logger, shouldReduce func() bool, idleInterval ...time.Duration) *BroadcasterController {
	idle := defaultIdleInterval
	if len(idleInterval) > 0 && idleInterval[0] > 0 {
		idle = idleInterval[0]
	}
	return &BroadcasterController{
		identityPacket: identity,
		port:           port,
		interval:       interval,
		idleInterval:   idle,
		shouldReduce:   shouldReduce,
		logger:         logger.With(log.String("component", "broadcaster")),
		owners:         make(map[string]struct{}),
		resetCh:        make(chan struct{}, 1),
	}
}

// Start launches the UDP broadcaster loop for the pairing owner.
// No-op if already running (ownership is still recorded).
func (bc *BroadcasterController) Start(parentCtx context.Context) {
	bc.StartOwned(parentCtx, OwnerPairing)
}

// Stop withdraws the pairing owner. The loop stops only when no owners
// remain, so a reconnect-driven broadcast survives `kcd pair` exiting.
func (bc *BroadcasterController) Stop() {
	bc.StopOwned(OwnerPairing)
}

// SetBrowseStarter registers the mDNS browse to run with the owned loop,
// launching immediately if an owner already holds it (startup race).
func (bc *BroadcasterController) SetBrowseStarter(starter func(ctx context.Context)) {
	bc.mu.Lock()
	defer bc.mu.Unlock()
	bc.browseStarter = starter
	if bc.running && bc.ownedCtx != nil && starter != nil {
		go starter(bc.ownedCtx)
	}
}

// StartOwned launches the loop (if needed) and records owner as needing it.
func (bc *BroadcasterController) StartOwned(parentCtx context.Context, owner string) {
	bc.mu.Lock()
	defer bc.mu.Unlock()

	bc.owners[owner] = struct{}{}
	if bc.running {
		return
	}

	ctx, cancel := context.WithCancel(parentCtx)
	bc.cancel = cancel
	bc.running = true
	bc.ownedCtx = ctx
	bc.generation++
	generation := bc.generation

	b := &Broadcaster{
		identityPacket: bc.identityPacket,
		port:           bc.port,
		interval:       bc.interval,
		idleInterval:   bc.idleInterval,
		logger:         bc.logger,
		resetCh:        bc.resetCh,
	}
	go func() {
		b.Run(ctx, bc.shouldReduce)
		bc.mu.Lock()
		// A Stop followed by another Start can install a newer run before this
		// goroutine exits. Only the run that still owns the generation may
		// clear shared state.
		if bc.generation == generation {
			bc.running = false
			bc.cancel = nil
			bc.ownedCtx = nil
		}
		bc.mu.Unlock()
	}()
	if bc.browseStarter != nil {
		go bc.browseStarter(ctx)
	}
}

// ResetBackoff restarts the broadcast cadence after a fresh network sighting.
func (bc *BroadcasterController) ResetBackoff() {
	bc.mu.Lock()
	defer bc.mu.Unlock()
	if !bc.running {
		return
	}
	select {
	case bc.resetCh <- struct{}{}:
	default:
	}
}

// StopOwned withdraws owner's need. No-op if the owner holds nothing.
func (bc *BroadcasterController) StopOwned(owner string) {
	bc.mu.Lock()
	defer bc.mu.Unlock()

	if _, ok := bc.owners[owner]; !ok {
		return
	}
	delete(bc.owners, owner)
	if len(bc.owners) > 0 || !bc.running || bc.cancel == nil {
		return
	}
	bc.cancel()
	bc.cancel = nil
	bc.running = false
}

// IsRunning reports whether the broadcast loop is currently active.
func (bc *BroadcasterController) IsRunning() bool {
	bc.mu.Lock()
	defer bc.mu.Unlock()
	return bc.running
}
