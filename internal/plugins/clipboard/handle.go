package clipboard

import (
	"context"
	"encoding/json"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// Handle processes incoming clipboard packets.
func (p *ClipboardPlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	p.mu.Lock()
	receive := p.receive
	p.mu.Unlock()
	if !receive {
		return nil
	}
	if pkt.Type == "kdeconnect.clipboard.file" {
		return p.handleClipboardFile(ctx, dev, pkt)
	}

	var body ClipboardBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		// Ignore if it's just connectivity notification (kdeconnect.clipboard.connect)
		// but failed to parse content.
		return nil
	}

	if body.Content == "" {
		return nil
	}

	p.mu.Lock()
	if body.Content == p.lastContent {
		p.mu.Unlock()
		return nil
	}
	if pkt.Type == "kdeconnect.clipboard.connect" {
		// Spec schemas/kdeconnect.clipboard.connect.json: If the timestamp is 0
		// or less than the local timestamp, the content should be ignored.
		if body.Timestamp == 0 || body.Timestamp < p.localChangedAt {
			p.mu.Unlock()
			return nil
		}
		p.localChangedAt = body.Timestamp
	} else {
		// Guard lastTimestamp under the same lock as lastContent — they form a
		// consistent pair and both fields are written from the TCP read goroutine.
		if body.Timestamp > 0 {
			if body.Timestamp < p.lastTimestamp {
				p.mu.Unlock()
				return nil
			}
			p.lastTimestamp = body.Timestamp
		}
		p.localChangedAt = time.Now().UnixMilli()
	}
	p.lastContent = body.Content
	p.mu.Unlock()

	// Spawning goroutine as Handlers must not block.
	go func() {
		switch backend, _ := p.getBackend(); backend {
		case backendWayland:
			// -n: wl-copy's trailing newline would differ from the guard and
			// make --watch echo the phone's clipboard straight back to it.
			if err := p.runCopy(context.Background(), p.clipboardCmd("wl-copy", "-n"), strings.NewReader(body.Content)); err != nil {
				p.logger.Warn("clipboard: failed to set clipboard", log.Error(err))
			}
		case backendX11:
			if err := p.runCopy(context.Background(), p.clipboardCmd("xclip", "-selection", "clipboard"), strings.NewReader(body.Content)); err != nil {
				p.logger.Warn("clipboard: failed to set clipboard", log.Error(err))
			}
		case backendDarwin:
			if err := p.runCopy(context.Background(), p.clipboardCmd("pbcopy"), strings.NewReader(body.Content)); err != nil {
				p.logger.Warn("clipboard: failed to set clipboard", log.Error(err))
			}
		default:
			p.logger.Debug("clipboard: no backend available, dropping inbound copy")
		}
	}()

	return nil
}

// ClipboardFileBody is the body of kdeconnect.clipboard.file.
type ClipboardFileBody struct {
	Filename string `json:"filename"`
}

const maxClipboardFileSize = 50 * 1024 * 1024 // 50 MB safety limit (matches KDE Connect C++)

func (p *ClipboardPlugin) handleClipboardFile(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	if runtime.GOOS == "darwin" {
		p.logger.Debug("clipboard file: binary clipboard is unsupported on macOS")
		return nil
	}
	if pkt.PayloadSize <= 0 || pkt.PayloadTransferInfo == nil {
		return nil
	}

	if pkt.PayloadSize > maxClipboardFileSize {
		p.logger.Warn("clipboard file: rejected payload exceeding size limit",
			log.Int64("size", pkt.PayloadSize),
			log.Int("limit_bytes", maxClipboardFileSize),
		)
		return nil
	}
	var body ClipboardFileBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil || body.Filename == "" {
		return nil
	}

	payloadPeer, hasPayloadLink := device.AsPayloadPeer(dev)
	remoteIP := dev.RemoteIP()
	if !hasPayloadLink && remoteIP == nil {
		return nil
	}

	payloadSize := pkt.PayloadSize
	transferInfo := *pkt.PayloadTransferInfo
	filename := body.Filename
	expectedFP := cert.PinnedFingerprint(dev.PeerCert())

	go func() {
		// Download to a temp file
		tmpFile, err := os.CreateTemp("", "kcd-clip-*"+filepath.Ext(filename))
		if err != nil {
			p.logger.Error("clipboard file: failed to create temp file", log.Error(err))
			return
		}
		tmpPath := tmpFile.Name()
		tmpFile.Close()
		defer os.Remove(tmpPath)

		dlCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if hasPayloadLink {
			_, err = payloadPeer.ReceivePayload(dlCtx, &transferInfo, payloadSize, tmpPath, transport.ReceiveOptions{MaxSize: maxClipboardFileSize, Sidechannel: p.sidechannel})
		} else {
			_, err = transport.ReceiveToFile(dlCtx, remoteIP, transferInfo.Port, payloadSize, tmpPath, p.tlsConfig, expectedFP, p.logger, transport.ReceiveOptions{MaxSize: maxClipboardFileSize, Sidechannel: p.sidechannel})
		}
		if err != nil {
			p.logger.Error("clipboard file: download failed", log.Error(err))
			return
		}

		// Detect MIME type from extension
		mimeType := mime.TypeByExtension(filepath.Ext(filename))
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}

		t, err := os.Open(tmpPath)
		if err != nil {
			return
		}
		defer t.Close()

		var cmd *exec.Cmd
		switch backend, _ := p.getBackend(); backend {
		case backendWayland:
			cmd = p.clipboardCmd("wl-copy", "-n", "--type", mimeType)
		case backendX11:
			cmd = p.clipboardCmd("xclip", "-selection", "clipboard", "-t", mimeType, "-i")
		case backendDarwin:
			return
		default:
			return
		}
		if err := p.runCopy(context.Background(), cmd, t); err != nil {
			p.logger.Warn("clipboard file: failed to set clipboard", log.Error(err))
		}
	}()

	return nil
}
