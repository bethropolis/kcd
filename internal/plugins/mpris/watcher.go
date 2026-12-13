package mpris

import (
	"context"
	"time"

	"github.com/bethropolis/kcd/internal/log"
	"github.com/godbus/dbus/v5"
)

func (p *MPRISPlugin) startWatcher(ctx context.Context) {
	if p.dbus == nil {
		p.logger.Warn("mpris: D-Bus not available, cannot start watcher")
		return
	}

	go func() {
		for {
			if ctx.Err() != nil {
				return
			}
			if err := p.runDBusWatcher(ctx); err != nil && ctx.Err() == nil {
				p.logger.Warn("mpris: D-Bus watcher exited, restarting in 3s", log.Error(err))
				select {
				case <-time.After(3 * time.Second):
				case <-ctx.Done():
					return
				}
			}
		}
	}()
}

func (p *MPRISPlugin) runDBusWatcher(ctx context.Context) error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	defer conn.Close()

	// Install the watcher's connection as the plugin's connection: state
	// reads and actions elsewhere use p.dbus, so after a bus restart they
	// must follow the watcher onto the new connection instead of reading
	// through the dead original forever.
	p.mu.Lock()
	oldConn := p.dbus
	p.dbus = conn
	p.mu.Unlock()
	if oldConn != nil && oldConn != conn {
		_ = oldConn.Close()
	}

	uniqueToDisplay := make(map[string]string)

	entries, err := listPlayersDBus(conn)
	if err != nil {
		// Not fatal: the watcher keeps running so players appearing later are
		// still picked up. Logged, since silence would present as empty tracker.
		p.logger.Warn("mpris: initial player listing failed", log.Error(err))
	}
	for _, e := range entries {
		var owner string
		if err := conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, e.busName).Store(&owner); err == nil {
			uniqueToDisplay[owner] = e.identity
			if err := conn.AddMatchSignal(
				dbus.WithMatchSender(e.busName),
				dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
				dbus.WithMatchMember("PropertiesChanged"),
				dbus.WithMatchObjectPath("/org/mpris/MediaPlayer2"),
			); err != nil {
				p.logger.Warn("mpris: match rule rejected", log.String("busName", e.busName), log.Error(err))
			}
			if err := conn.AddMatchSignal(
				dbus.WithMatchSender(e.busName),
				dbus.WithMatchInterface("org.mpris.MediaPlayer2.Player"),
				dbus.WithMatchMember("Seeked"),
			); err != nil {
				p.logger.Warn("mpris: match rule rejected", log.String("busName", e.busName), log.Error(err))
			}
			p.addPlayer(e.busName, owner, e.identity, e.shortName)
		}
	}

	// Restrict NameOwnerChanged to the MPRIS namespace so unrelated session-bus
	// clients do not wake the watcher.
	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg0Namespace("org.mpris.MediaPlayer2"),
	); err != nil {
		return err
	}

	// Sized for a burst of player churn (browser restarts, several
	// players appearing at once).
	ch := make(chan *dbus.Signal, 256)
	conn.Signal(ch)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-p.reconcileCh:
			p.safeReconcile(conn, uniqueToDisplay)
		case sig := <-ch:
			if sig == nil {
				continue
			}
			p.safeHandleSignal(sig, conn, uniqueToDisplay)
		}
	}
}

// safeReconcile and safeHandleSignal are defense in depth: variant
// extraction is comma-ok, but a panicking handler on this goroutine (which
// has no dispatcher recovery) would kill the daemon over one bad player.
func (p *MPRISPlugin) safeReconcile(conn *dbus.Conn, uniqueToDisplay map[string]string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			p.logger.Error("mpris: reconcile panic recovered", log.Any("error", recovered))
		}
	}()
	p.reconcilePlayers(conn, uniqueToDisplay)
}

func (p *MPRISPlugin) safeHandleSignal(sig *dbus.Signal, conn *dbus.Conn, uniqueToDisplay map[string]string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			p.logger.Error("mpris: signal handler panic recovered",
				log.Any("error", recovered), log.String("signal", sig.Name))
		}
	}()
	switch classifySignal(sig.Name) {
	case signalKindNameOwnerChanged:
		p.handleNameOwnerChanged(sig, conn, uniqueToDisplay)
	case signalKindSeeked:
		p.handleSeeked(sig, uniqueToDisplay)
	case signalKindPropertiesChanged:
		p.handlePropertiesChanged(sig, uniqueToDisplay)
	}
}
