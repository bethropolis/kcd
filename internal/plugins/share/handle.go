package share

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	desktopclipboard "github.com/bethropolis/kcd/internal/desktop/clipboard"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/sysexec"
	"github.com/bethropolis/kcd/internal/transport"
)

func (p *SharePlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	if pkt.Type == "kdeconnect.share.request.update" {
		// Per-file progress is tracked via the side channel.
		return nil
	}
	if p.cfg.Accept == "never" {
		p.Logger.Debug("share: inbound share disabled")
		return nil
	}
	var body ShareBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return fmt.Errorf("share: parse body: %w", err)
	}

	// The peer's 'open' flag is intentionally ignored in favor of the local
	// auto_open policy to protect against remote code execution.

	if body.Text != "" && pkt.PayloadTransferInfo == nil {
		p.Logger.Info("share: received text", log.Int("bytes", len(body.Text)))
		if p.bus != nil {
			p.bus.Publish(events.TypeShareText, dev.ID(), map[string]string{"text": body.Text})
		}
		if p.cfg.TextAction == "clipboard" {
			go func() {
				if err := desktopclipboard.SetText(context.Background(), body.Text, nil); err != nil {
					p.Logger.Warn("share: clipboard update failed", log.Error(err))
				}
			}()
		}
		return nil
	}

	if body.Url != "" && pkt.PayloadTransferInfo == nil {
		p.Logger.Info("share: received url", log.String("url", body.Url))
		if p.bus != nil {
			p.bus.Publish(events.TypeShareURL, dev.ID(), map[string]string{"url": body.Url})
		}
		// Only http(s) may reach the desktop opener (other schemes hit unrelated
		// handlers); the URL event still emits either way.
		if p.cfg.URLAction == "open" {
			if isOpenableURL(body.Url) {
				cmd := p.cfg.OpenCommand
				if cmd == "" {
					cmd = defaultOpenCommand()
				}
				if err := sysexec.StartDetached(context.Background(), cmd, body.Url); err != nil {
					p.Logger.Debug("share: url open failed", log.Error(err))
				}
			} else {
				p.Logger.Warn("share: refusing to open non-http(s) URL",
					log.String("url", body.Url))
			}
		}
		return nil
	}

	if pkt.PayloadSize < -1 || pkt.PayloadTransferInfo == nil {
		return nil
	}
	if pkt.PayloadSize > p.cfg.MaxFileSize {
		return fmt.Errorf("share: payload size %d exceeds configured limit %d", pkt.PayloadSize, p.cfg.MaxFileSize)
	}

	safeName := SanitizeFilename(body.Filename)
	if err := os.MkdirAll(p.DownloadDir, 0755); err != nil {
		return fmt.Errorf("share: critical - failed to create download dir %s: %w", p.DownloadDir, err)
	}

	destPath := filepath.Join(p.DownloadDir, safeName)
	createdPlaceholder := false
	if !p.cfg.Overwrite {
		var err error
		destPath, err = EnsureUnique(p.DownloadDir, safeName)
		if err != nil {
			return fmt.Errorf("share: collision handling: %w", err)
		}
		createdPlaceholder = true
	}

	payloadPeer, hasPayloadLink := device.AsPayloadPeer(dev)
	remoteIP := dev.RemoteIP()
	if !hasPayloadLink && remoteIP == nil {
		if createdPlaceholder {
			_ = os.Remove(destPath)
		}
		return fmt.Errorf("share: failed to resolve remote peer IP")
	}

	payloadSize := pkt.PayloadSize
	transferInfo := *pkt.PayloadTransferInfo
	payloadPort := transferInfo.Port
	expectedFP := cert.PinnedFingerprint(dev.PeerCert())

	// Bound concurrent receives; checked before spawning so a flooding
	// peer cannot stack goroutines and temp files without limit. The
	// semaphore is lazily created for struct-literal plugins in tests.
	p.mu.Lock()
	if p.receiveSem == nil {
		p.receiveSem = make(chan struct{}, maxConcurrentShareReceives)
	}
	sem := p.receiveSem
	p.mu.Unlock()
	select {
	case sem <- struct{}{}:
	default:
		if createdPlaceholder {
			_ = os.Remove(destPath)
		}
		return fmt.Errorf("share: too many concurrent receives")
	}

	recvCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shareReceiveTimeout)
	recvID := p.trackReceive(dev.ID(), cancel)

	go func() {
		defer cancel()
		defer p.untrackReceive(dev.ID(), recvID)
		defer func() { <-sem }()
		defer debug.FreeOSMemory()

		var onProgress func(int64, int64)
		if p.bus != nil {
			throttle := newProgressThrottle(p.bus, dev.ID(), body.Filename, payloadSize)
			onProgress = throttle.Update
		}

		var err error
		if hasPayloadLink {
			_, err = payloadPeer.ReceivePayload(recvCtx, &transferInfo, payloadSize, destPath, transport.ReceiveOptions{
				MaxSize:     p.cfg.MaxFileSize,
				OnProgress:  onProgress,
				Sidechannel: p.sidechannel,
			})
		} else {
			err = ReceiveSideChannel(recvCtx, remoteIP, payloadPort, payloadSize, destPath, p.TLSConfig, expectedFP, onProgress, p.Logger, p.sidechannel)
		}
		if err != nil {
			if createdPlaceholder {
				_ = os.Remove(destPath)
			}
			p.Logger.Error("share receive failed", log.Error(err))
			if p.bus != nil {
				p.bus.Publish(events.TypeShareComplete, dev.ID(), map[string]interface{}{
					"file":    body.Filename,
					"success": false,
					"error":   err.Error(),
				})
			}
		} else {
			if body.LastModified > 0 {
				modTime := time.UnixMilli(body.LastModified)
				if err := os.Chtimes(destPath, modTime, modTime); err != nil {
					p.Logger.Debug("share: failed to restore file timestamps", log.Error(err))
				}
			}

			if p.bus != nil {
				p.bus.Publish(events.TypeShareComplete, dev.ID(), map[string]interface{}{
					"file":    body.Filename,
					"success": true,
				})
			}
			if p.cfg.AutoOpen {
				// Never auto-open executable content (code execution); the file
				// is still saved and announced for manual opening.
				if autoOpenBlocked(destPath) {
					p.Logger.Warn("share: refusing to auto-open executable file",
						log.String("file", destPath))
				} else {
					cmd := p.cfg.OpenCommand
					if cmd == "" {
						cmd = defaultOpenCommand()
					}
					absPath, err := filepath.Abs(destPath)
					if err != nil {
						absPath = destPath
					}
					if err := sysexec.StartDetached(context.Background(), cmd, absPath); err != nil {
						p.Logger.Debug("share: auto-open failed", log.String("command", cmd), log.Error(err))
					}
				}
			}
		}
	}()

	return nil
}

func defaultOpenCommand() string {
	return defaultOpenCommandFor(runtime.GOOS)
}

func defaultOpenCommandFor(goos string) string {
	if goos == "darwin" {
		return "open"
	}
	return "xdg-open"
}
