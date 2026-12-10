package mpris

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

type nativeMediaBackend interface {
	Players(context.Context) ([]string, error)
	State(context.Context, string) (*NowPlaying, error)
	Action(context.Context, string, string, *int64, *int64, *int, *bool, string) error
}

func (p *MPRISPlugin) refreshNativePlayers(ctx context.Context) {
	if p.nativeMedia == nil {
		return
	}
	names, err := p.nativeMedia.Players(ctx)
	if err != nil {
		p.logger.Debug("mpris: native player discovery failed", log.Error(err))
		return
	}
	active := make(map[string]struct{}, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			active[name] = struct{}{}
		}
	}
	p.mu.Lock()
	changed := false
	for name := range p.players {
		if p.players[name].busName != "" {
			continue
		}
		if _, ok := active[name]; !ok {
			delete(p.players, name)
			delete(p.lastTracks, name)
			delete(p.lastStates, name)
			changed = true
		}
	}
	for name := range active {
		if _, ok := p.players[name]; !ok {
			p.players[name] = &trackedPlayer{displayName: name, shortName: name}
			changed = true
		}
	}
	p.mu.Unlock()
	if changed {
		p.sendPlayerListBroadcast()
	}
	for name := range active {
		state, err := p.nativeMedia.State(ctx, name)
		if err != nil || state == nil {
			if err == nil {
				err = errors.New("native backend returned no player state")
			}
			p.logger.Debug("mpris: native player state query failed", log.String("player", name), log.Error(err))
			continue
		}
		p.mu.RLock()
		publish := localStateChanged(time.Now().UnixMilli(), state, p.lastStates[name])
		p.mu.RUnlock()
		if publish {
			p.storeLocalState(name, state)
			p.broadcast(state)
		}
	}
}
