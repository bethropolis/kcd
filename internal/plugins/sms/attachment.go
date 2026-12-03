package sms

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/fsutil"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// handleAttachmentFile downloads an MMS attachment file sent by the phone.
func (p *SMSPlugin) handleAttachmentFile(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	if pkt.Body == nil {
		return nil
	}

	var body AttachmentFileBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return fmt.Errorf("sms: unmarshal attachment body: %w", err)
	}

	if body.Filename == "" {
		return nil
	}

	if pkt.PayloadTransferInfo == nil ||
		(pkt.PayloadTransferInfo.Port == 0 && pkt.PayloadTransferInfo.UUID == "") {
		p.logger.Warn("sms: attachment file received without transfer info (inline payload not supported)")
		return nil
	}

	cleanName := cleanFilename(body.Filename)
	destPath := filepath.Join(p.cacheDir, cleanName)

	payloadPeer, hasPayloadLink := device.AsPayloadPeer(dev)
	remoteIP := dev.RemoteIP()
	if !hasPayloadLink && remoteIP == nil {
		return fmt.Errorf("sms: failed to resolve remote peer IP")
	}

	transferInfo := *pkt.PayloadTransferInfo
	payloadSize := pkt.PayloadSize
	expectedFP := cert.PinnedFingerprint(dev.PeerCert())

	go func() {
		dlCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		var err error
		if hasPayloadLink {
			if payloadSize <= 0 || payloadSize > maxSMSAttachmentBytes {
				err = fmt.Errorf("sms: refusing attachment with invalid size %d (limit %d)", payloadSize, maxSMSAttachmentBytes)
			} else {
				_, err = payloadPeer.ReceivePayload(dlCtx, &transferInfo, payloadSize, destPath, transport.ReceiveOptions{MaxSize: maxSMSAttachmentBytes, Sidechannel: p.sidechannel})
			}
		} else {
			err = p.receiveAttachment(dlCtx, remoteIP, transferInfo.Port, payloadSize, destPath, expectedFP)
		}
		if err != nil {
			p.logger.Error("sms: attachment download failed", log.Error(err))
			return
		}
		p.logger.Info("sms: attachment downloaded",
			log.String("path", destPath),
			log.String("filename", body.Filename),
		)
		threadID := body.ThreadID
		if threadID == 0 {
			if v, ok := p.attachmentThreads.LoadAndDelete(body.Filename); ok {
				if id, ok := v.(int64); ok {
					threadID = id
				}
			}
		}
		if p.bus != nil {
			p.bus.Publish(events.TypeSMSAttachment, dev.ID(), map[string]any{
				"filename":  body.Filename,
				"path":      destPath,
				"thread_id": threadID,
			})
		}
	}()

	return nil
}

// receiveAttachment downloads the file over TLS, capped at the declared
// payload size (itself bounded) so a malicious peer can't fill the disk.
func (p *SMSPlugin) receiveAttachment(ctx context.Context, ip net.IP, port int, size int64, destPath string, expectedFP string) error {
	if size <= 0 || size > maxSMSAttachmentBytes {
		return fmt.Errorf("sms: refusing attachment with invalid size %d (limit %d)", size, maxSMSAttachmentBytes)
	}
	_, err := transport.ReceiveToFile(ctx, ip, port, size, destPath, p.tlsConfig, expectedFP, p.logger, transport.ReceiveOptions{MaxSize: maxSMSAttachmentBytes, Sidechannel: p.sidechannel})
	if err != nil {
		return fmt.Errorf("sms: receive attachment data: %w", err)
	}

	return nil
}

// cleanFilename hardens attachment paths by delegating to the unified fsutil sanitizer.
func cleanFilename(name string) string {
	return fsutil.SanitizeFilename(name, "downloaded_attachment")
}
