package daemon

import (
	"crypto/tls"
	"crypto/x509"
	"runtime"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/battery"
	"github.com/bethropolis/kcd/internal/plugins/clipboard"
	"github.com/bethropolis/kcd/internal/plugins/connectivity"
	"github.com/bethropolis/kcd/internal/plugins/contacts"
	"github.com/bethropolis/kcd/internal/plugins/digitizer"
	"github.com/bethropolis/kcd/internal/plugins/findmyphone"
	"github.com/bethropolis/kcd/internal/plugins/findthisdevice"
	"github.com/bethropolis/kcd/internal/plugins/lockdevice"
	"github.com/bethropolis/kcd/internal/plugins/mousepad"
	"github.com/bethropolis/kcd/internal/plugins/mpris"
	"github.com/bethropolis/kcd/internal/plugins/notification"
	"github.com/bethropolis/kcd/internal/plugins/pair"
	"github.com/bethropolis/kcd/internal/plugins/ping"
	"github.com/bethropolis/kcd/internal/plugins/presenter"
	"github.com/bethropolis/kcd/internal/plugins/remotesystemvolume"
	"github.com/bethropolis/kcd/internal/plugins/runcommand"
	"github.com/bethropolis/kcd/internal/plugins/sftp"
	"github.com/bethropolis/kcd/internal/plugins/share"
	"github.com/bethropolis/kcd/internal/plugins/sms"
	"github.com/bethropolis/kcd/internal/plugins/systemvolume"
	"github.com/bethropolis/kcd/internal/plugins/telephony"
	"github.com/bethropolis/kcd/internal/transport"
)

func setupPlugins(cfg *config.Config, bus *events.Bus, tlsCfg *tls.Config, logger log.Logger, devices *device.Registry, localCert *x509.Certificate, saveDevices func(), plugins *plugin.Registry) *pair.PairPlugin {
	sidechannel := transport.SidechannelOptions{
		Timeout:        config.Duration(cfg.Network.SidechannelTimeout),
		IdleTimeout:    config.Duration(cfg.Network.TransferIdleTimeout),
		KeepAliveIdle:  config.Duration(cfg.Network.KeepAliveIdle),
		MaxPayloadSize: cfg.Share.MaxFileSize,
		PortMin:        cfg.Share.PortMin,
		PortMax:        cfg.Share.PortMax,
	}
	pairPlugin := pair.NewPairPlugin(devices, localCert, cfg.Pairing, saveDevices, bus, logger)
	plugins.Register(pairPlugin)
	plugins.SetDevicePluginPolicy(cfg.PluginEnabledForDevice)
	// Unpairing revokes SFTP host-key trust even when the phone initiates it;
	// an ordinary disconnect keeps the pin. The unpair callback also fires
	// when a paired phone merely re-requests pairing (Paired ->
	// PairRequestedByPeer), so require the terminal Unpaired state before
	// treating it as an explicit trust reset.
	pairPlugin.SetLifecycleCallbacks(plugins.OnConnect, func(dev device.Peer) {
		plugins.OnDisconnect(dev)
		if dev.State() != device.StateUnpaired {
			return
		}
		if pl, ok := plugins.GetByName("SFTP"); ok {
			if sftpPlugin, ok := pl.(*sftp.SftpPlugin); ok {
				if err := sftpPlugin.ForgetDevice(dev.ID()); err != nil {
					logger.Warn("sftp: failed to reset SSH host-key trust on unpair",
						log.String("device_id", dev.ID()),
						log.Error(err),
					)
				}
			}
		}
		// Cache wiping must not depend on who initiated the unpair: the
		// local handleUnpair route forgets contacts itself, so this
		// covers the phone-initiated path to the same terminal state.
		if pl, ok := plugins.GetByName("Contacts"); ok {
			if contactsPlugin, ok := pl.(*contacts.ContactsPlugin); ok {
				if err := contactsPlugin.ForgetDevice(dev.ID()); err != nil {
					logger.Warn("contacts: failed to wipe cached address book on unpair",
						log.String("device_id", dev.ID()),
						log.Error(err),
					)
				}
			}
		}
	})
	if cfg.Plugins.Battery {
		plugins.Register(battery.NewBatteryPlugin(cfg.Battery, bus, logger, cfg.Notifications))
	}
	if cfg.Plugins.Notification {
		notif := notification.NewNotificationPlugin(cfg.Notification, bus, tlsCfg, logger, cfg.Backends.Notify, sidechannel)
		notif.SetFilters(cfg.Notifications.Filters())
		plugins.Register(notif)
	}
	if cfg.Plugins.Clipboard {
		clipboardPlugin := clipboard.NewClipboardPlugin(tlsCfg, logger, cfg.Clipboard.PushOnConnect, sidechannel)
		clipboardPlugin.SetPolicy(cfg.Clipboard.Receive, cfg.Clipboard.Send)
		plugins.Register(clipboardPlugin)
	}
	if cfg.Plugins.Share {
		plugins.Register(share.NewSharePlugin(cfg.DownloadDir, cfg.Share, tlsCfg, bus, logger, sidechannel))
	}
	if cfg.Plugins.RunCommand {
		plugins.Register(runcommand.NewRunCommandPlugin(cfg.Commands, cfg.CommandsPerDevice, bus, logger, runcommand.Options{
			Timeout: time.Duration(cfg.RunCommand.DefaultTimeout),
		}))
	}
	if cfg.Plugins.Ping {
		plugins.Register(ping.NewPingPlugin(cfg.Ping, bus, logger, cfg.Notifications))
	}
	if cfg.Plugins.Telephony {
		plugins.Register(telephony.NewTelephonyPlugin(bus, logger, cfg.Notifications))
	}
	if cfg.Plugins.Connectivity {
		plugins.Register(connectivity.NewConnectivityPlugin(bus))
	}
	if cfg.Plugins.MPRIS {
		plugins.Register(mpris.NewMPRISPluginWithOptions(tlsCfg, bus, cfg.Plugins.PauseMusic, cfg.MPRIS, logger, sidechannel, cfg.Cache.AlbumArtDir))
	}
	if cfg.Plugins.Mousepad {
		plugins.Register(mousepad.NewMousepadPlugin(cfg.Mousepad, logger))
	}
	if cfg.Plugins.Presenter {
		plugins.Register(presenter.NewPresenterPlugin(logger, cfg.Presenter))
	}
	if cfg.Plugins.SFTP {
		plugins.Register(sftp.NewSftpPlugin(cfg.SFTP, bus, logger))
	}
	if cfg.Plugins.FindMyPhone {
		plugins.Register(findmyphone.NewFindMyPhonePlugin())
	}
	if cfg.Plugins.FindThisDevice {
		plugins.Register(findthisdevice.NewFindThisDevicePlugin(bus, logger))
	}
	if cfg.Plugins.LockDevice {
		plugins.Register(lockdevice.NewLockDevicePlugin(cfg.LockDevice, bus, logger))
	}
	if cfg.Plugins.SystemVolume {
		plugins.Register(systemvolume.NewSystemVolumePlugin(bus, logger))
	}
	if cfg.Plugins.SMS {
		plugins.Register(sms.NewSMSPlugin(cfg.SMS, bus, tlsCfg, logger, sms.Options{
			CacheDir:      cfg.Cache.SMSAttachmentsDir,
			Sidechannel:   sidechannel,
			Notifications: cfg.Notifications,
		}))
	}
	if cfg.Plugins.Contacts {
		plugins.Register(contacts.NewContactsPlugin(bus, logger, cfg.Cache.ContactsDir))
	}
	if cfg.Plugins.RemoteSystemVolume {
		plugins.Register(remotesystemvolume.NewRemoteSystemVolumePlugin(bus, logger))
	}
	if cfg.Plugins.Digitizer && runtime.GOOS == "darwin" {
		logger.Warn("digitizer: unsupported on macOS")
	} else if cfg.Plugins.Digitizer {
		plugins.Register(digitizer.NewDigitizerPlugin(bus, logger))
	}

	return pairPlugin
}
