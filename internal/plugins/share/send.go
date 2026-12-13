package share

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// SendOption customizes SendFile.
type SendOption func(*sendOptions)

type sendOptions struct {
	onDone func()
}

// WithOnDone registers a cleanup called exactly once when the transfer is
// finished: on every pre-transfer error path and when the transfer
// goroutine exits. Post-spawn error paths (invitation build/send) rely on
// the goroutine, which the error path closes, so the callback still fires
// exactly once.
func WithOnDone(f func()) SendOption {
	return func(o *sendOptions) { o.onDone = f }
}

func (p *SharePlugin) SendFile(ctx context.Context, dev device.Peer, filePath string, opts ...SendOption) error {
	var o sendOptions
	for _, opt := range opts {
		opt(&o)
	}
	var doneOnce sync.Once
	done := func() {
		doneOnce.Do(func() {
			if o.onDone != nil {
				o.onDone()
			}
		})
	}
	// Pre-goroutine failures never start a transfer; the callback owns
	// cleanup there. After the goroutine starts, only it calls done.
	fail := func(err error) error {
		done()
		return err
	}

	f, err := os.Open(filePath)
	if err != nil {
		return fail(fmt.Errorf("share: open file: %w", err))
	}
	stat, err := f.Stat()
	f.Close() // Close immediately; AcceptAndSend opens it again exactly when the phone connects.
	if err != nil {
		return fail(fmt.Errorf("share: stat file: %w", err))
	}

	if stat.IsDir() {
		return fail(fmt.Errorf("share: directory transfer is not supported"))
	}

	var sender transport.PayloadSender
	var legacyListener net.Listener
	var legacyPort int
	if peer, ok := device.AsPayloadPeer(dev); ok {
		sender, err = peer.PreparePayloadSend(ctx, filePath, stat.Size())
		if err != nil {
			return fail(err)
		}
	} else {
		legacyListener, legacyPort, err = transport.ListenSidechannel(ctx, p.cfg.PortMin, p.cfg.PortMax)
		if err != nil {
			return fail(err)
		}
	}

	var onProgress func(int64, int64)
	if p.bus != nil {
		throttle := newProgressThrottle(p.bus, dev.ID(), filepath.Base(filePath), stat.Size())
		onProgress = throttle.Update
	}
	expectedFP := cert.PinnedFingerprint(dev.PeerCert())

	// Handle the transfer in the background so IPC returns instantly.
	go func() {
		defer debug.FreeOSMemory()
		defer done()

		var err error
		if sender != nil {
			err = sender.Send(context.Background(), onProgress)
			_ = sender.Close()
		} else {
			timeout := time.Duration(p.cfg.AcceptTimeoutSecs) * time.Second
			if timeout == 0 {
				timeout = 2 * time.Minute
			}
			err = transport.AcceptAndSend(legacyListener, filePath, p.TLSConfig, dev.ID(), expectedFP, timeout, onProgress, p.Logger, p.cfg.PortMin, p.cfg.PortMax, p.sidechannel)
		}

		if err != nil {
			p.Logger.Error("share: send failed",
				log.String("device_id", dev.ID()),
				log.String("file", filepath.Base(filePath)),
				log.Error(err),
			)
		} else {
			p.Logger.Info("share: send complete",
				log.String("device_id", dev.ID()),
				log.String("file", filepath.Base(filePath)),
			)
		}

		if p.bus != nil {
			payload := map[string]interface{}{
				"file":    filepath.Base(filePath),
				"success": err == nil,
			}
			if err != nil {
				payload["error"] = err.Error()
			}
			p.bus.Publish(events.TypeShareComplete, dev.ID(), payload)
		}
	}()

	modTime := stat.ModTime().UnixMilli()

	pkt, err := protocol.NewPacket("kdeconnect.share.request", ShareBody{
		Filename:         filepath.Base(filePath),
		NumberOfFiles:    1,
		TotalPayloadSize: stat.Size(),
		LastModified:     modTime,
		CreationTime:     modTime,
	})
	if err != nil {
		if sender != nil {
			_ = sender.Close()
		} else {
			_ = legacyListener.Close()
		}
		return err
	}

	pkt.PayloadSize = stat.Size()
	if sender != nil {
		pkt.PayloadTransferInfo = sender.TransferInfo()
	} else {
		pkt.PayloadTransferInfo = &protocol.TransferInfo{Port: legacyPort}
	}

	fields := []log.Field{
		log.String("device_id", dev.ID()),
		log.String("file", filepath.Base(filePath)),
		log.Int64("size", pkt.PayloadSize),
	}
	if pkt.PayloadTransferInfo.Port > 0 {
		fields = append(fields, log.Int("port", pkt.PayloadTransferInfo.Port))
	}
	if pkt.PayloadTransferInfo.UUID != "" {
		fields = append(fields, log.String("uuid", pkt.PayloadTransferInfo.UUID))
	}
	p.Logger.Info("share: sending transfer invitation", fields...)

	if err := dev.Send(pkt); err != nil {
		if sender != nil {
			_ = sender.Close()
		} else {
			_ = legacyListener.Close()
		}
		return err
	}
	return nil
}

// SendText sends a text snippet to the remote device.
func (p *SharePlugin) SendText(ctx context.Context, dev device.Peer, text string) error {
	pkt, err := protocol.NewPacket("kdeconnect.share.request", ShareBody{
		Text: text,
	})
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

// SendURL sends a URL to open on the remote device.
func (p *SharePlugin) SendURL(ctx context.Context, dev device.Peer, url string) error {
	pkt, err := protocol.NewPacket("kdeconnect.share.request", ShareBody{
		Url: url,
	})
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}
