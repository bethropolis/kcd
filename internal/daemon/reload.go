package daemon

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/notification"
	"github.com/bethropolis/kcd/internal/plugins/runcommand"
)

// watchConfigReload installs a SIGHUP handler to reload dynamic configuration.
func watchConfigReload(ctx context.Context, env *transportEnv) {
	cfg := env.cfg
	devices := env.devices
	plugins := env.plugins
	logger := env.logger
	sighupCh := make(chan os.Signal, 1)
	signal.Notify(sighupCh, syscall.SIGHUP)
	go func() {
		defer signal.Stop(sighupCh)
		for {
			select {
			case <-ctx.Done():
				return
			case <-sighupCh:
				logger.Info("SIGHUP received, reloading config")
				newCfg, err := config.Load(cfg.ConfigPath)
				if err != nil {
					logger.Error("config reload failed", log.Error(err))
					continue
				}

				if rc, ok := plugin.Lookup[*runcommand.RunCommandPlugin](plugins); ok {
					rc.SetCommands(newCfg.Commands, newCfg.CommandsPerDevice)
					for _, dev := range devices.Connected() {
						if err := rc.SendCommandList(dev); err != nil {
							logger.Warn("failed to push commands on reload",
								log.String("device_id", dev.ID()),
								log.Error(err),
							)
						}
					}
					logger.Info("reloaded commands",
						log.Int("global", len(newCfg.Commands)),
						log.Int("per_device", len(newCfg.CommandsPerDevice)),
					)
				}

				if notifPl, ok := plugin.Lookup[*notification.NotificationPlugin](plugins); ok {
					notifPl.SetFilters(newCfg.Notifications.Filters())
					logger.Info("reloaded notification filters")
				}

				// Record the level config_get advertises (cfg itself is
				// shared with concurrent handlers and must not be mutated).
				env.setLiveLogLevel(newCfg.LogLevel)
				logger.SetLevel(newCfg.LogLevel)
			}
		}
	}()
}
