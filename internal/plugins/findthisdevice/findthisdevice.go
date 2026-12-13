package findthisdevice

import (
	"context"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/bethropolis/kcd/internal/desktop/audio"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/sysexec"
)

var _ plugin.Plugin = (*FindThisDevicePlugin)(nil)

type FindThisDevicePlugin struct {
	bus     *events.Bus
	logger  log.Logger
	audio   *audio.Backend
	exec    *sysexec.Exec
	playing atomic.Bool
}

func NewFindThisDevicePlugin(bus *events.Bus, logger log.Logger, executors ...*sysexec.Exec) *FindThisDevicePlugin {
	exec := sysexec.New(nil)
	if len(executors) > 0 && executors[0] != nil {
		exec = executors[0]
	}
	return &FindThisDevicePlugin{bus: bus, logger: logger, audio: audio.New(exec), exec: exec}
}

func (p *FindThisDevicePlugin) Name() string           { return "FindThisDevice" }
func (p *FindThisDevicePlugin) Timeout() time.Duration { return 5 * time.Second }
func (p *FindThisDevicePlugin) IncomingTypes() []string {
	return []string{"kdeconnect.findmyphone.request"}
}
func (p *FindThisDevicePlugin) OutgoingTypes() []string { return []string{} }

func (p *FindThisDevicePlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	p.logger.Info("ring request received", log.String("device_id", dev.ID()))

	if !p.playing.CompareAndSwap(false, true) {
		p.logger.Debug("findthisdevice: ring already in progress, ignoring duplicate")
		return nil
	}

	go func() {
		defer p.playing.Store(false)
		p.playAlarm()
		p.bus.Publish(events.TypeRingReceived, dev.ID(), nil)
	}()

	return nil
}

func (p *FindThisDevicePlugin) OnConnect(dev device.Peer)    {}
func (p *FindThisDevicePlugin) OnDisconnect(dev device.Peer) {}

func (p *FindThisDevicePlugin) playAlarm() {
	if runtime.GOOS == "darwin" {
		p.playDarwinAlarm()
		return
	}
	soundFile := p.findSoundFile()
	if soundFile == "" {
		p.logger.Warn("findthisdevice: no alarm sound file found (tried freedesktop and Oxygen paths)")
		return
	}

	restore := p.unmuteAudio()
	defer restore()

	players := []struct {
		cmd  string
		args []string
	}{
		{"paplay", []string{soundFile}},
		{"play", []string{soundFile}},
		{"aplay", []string{soundFile}},
	}

	for _, player := range players {
		// Preflight with LookPath: fall through only when the binary is
		// missing. A present-but-failing player (busy server, bad file)
		// must not spray the remaining tools at possibly wrong devices,
		// and each attempt gets its own timeout budget.
		if _, err := p.exec.LookPath(player.cmd); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err := p.exec.Run(ctx, player.cmd, player.args...)
		cancel()
		if err == nil {
			return
		}
		p.logger.Warn("findthisdevice: sound player failed", log.String("cmd", player.cmd), log.Error(err))
		return
	}

	p.logger.Warn("findthisdevice: no sound player found (tried paplay, play, aplay)")
}

func (p *FindThisDevicePlugin) playDarwinAlarm() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	playCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	for playCtx.Err() == nil {
		if _, err := p.exec.Run(playCtx, "afplay", "/System/Library/Sounds/Ping.aiff"); err != nil {
			if playCtx.Err() == nil {
				p.logger.Warn("findthisdevice: failed to play macOS alarm", log.Error(err))
			}
			return
		}
	}
}

var alarmSoundCandidates = []string{
	"/usr/share/sounds/freedesktop/stereo/phone-incoming-call.oga",
	"/usr/share/sounds/Oxygen-Im-Phone-Ring.ogg",
	"/usr/share/sounds/freedesktop/stereo/alarm-clock-elapsed.oga",
	"/usr/share/sounds/freedesktop/stereo/complete.oga",
}

func (p *FindThisDevicePlugin) findSoundFile() string {
	for _, path := range alarmSoundCandidates {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func (p *FindThisDevicePlugin) unmuteAudio() func() {
	if !p.audio.Available() {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, wasMuted, err := p.audio.Read(ctx)
	if err != nil {
		p.logger.Debug("findthisdevice: audio state unreadable, alarm may stay muted", log.Error(err))
		return func() {}
	}
	if wasMuted {
		muteCtx, muteCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer muteCancel()
		if err := p.audio.SetMuted(muteCtx, false); err != nil {
			p.logger.Warn("findthisdevice: failed to unmute audio", log.Error(err))
		}
	}
	return func() {
		if wasMuted {
			restoreCtx, restoreCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer restoreCancel()
			if err := p.audio.SetMuted(restoreCtx, true); err != nil {
				p.logger.Warn("findthisdevice: failed to restore audio mute", log.Error(err))
			}
		}
	}
}
