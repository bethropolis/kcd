package sms

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/fsutil"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// maxConcurrentAttachmentDownloads bounds parallel MMS attachment
// receives, matching the share/art receive caps elsewhere.
const maxConcurrentAttachmentDownloads = 2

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

	// Bound concurrent downloads before allocating a destination:
	// attachments are peer-paced, so a flooding phone must not stack
	// goroutines and placeholder files without limit.
	p.mu.Lock()
	if p.attachmentSem == nil {
		p.attachmentSem = make(chan struct{}, maxConcurrentAttachmentDownloads)
	}
	sem := p.attachmentSem
	p.mu.Unlock()
	select {
	case sem <- struct{}{}:
	default:
		return fmt.Errorf("sms: too many concurrent attachment downloads")
	}

	cleanName := cleanFilename(body.Filename)
	// Unique destination: collisions (same filename twice, or case variants
	// on case-insensitive filesystems) must not overwrite earlier files.
	destPath, err := fsutil.EnsureUnique(p.cacheDir, cleanName)
	if err != nil {
		<-sem
		return fmt.Errorf("sms: create attachment destination: %w", err)
	}

	payloadPeer, hasPayloadLink := device.AsPayloadPeer(dev)
	remoteIP := dev.RemoteIP()
	if !hasPayloadLink && remoteIP == nil {
		<-sem
		_ = os.Remove(destPath)
		return fmt.Errorf("sms: failed to resolve remote peer IP")
	}

	transferInfo := *pkt.PayloadTransferInfo
	payloadSize := pkt.PayloadSize
	expectedFP := cert.PinnedFingerprint(dev.PeerCert())

	go func() {
		defer func() { <-sem }()
		dlCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		// Take the thread mapping now so every exit path (failure, no
		// reply shape, ThreadID present) drops the entry exactly once.
		threadID := body.ThreadID
		if v, ok := p.attachmentThreads.LoadAndDelete(body.Filename); ok && threadID == 0 {
			if tracked, ok := v.(trackedAttachment); ok {
				threadID = tracked.threadID
			}
		}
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
			_ = os.Remove(destPath)
			if p.bus != nil {
				p.bus.Publish(events.TypeSMSAttachment, dev.ID(), map[string]any{
					"filename":  body.Filename,
					"thread_id": threadID,
					"error":     err.Error(),
				})
			}
			return
		}
		p.pruneAttachmentCache()
		p.logger.Info("sms: attachment downloaded",
			log.String("path", destPath),
			log.String("filename", body.Filename),
		)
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

// pruneAttachmentCache deletes oldest cached attachments until the cache
// is within maxSMSAttachmentCacheBytes. Called on download only (no idle
// timers); the just-downloaded file is newest and survives unless it alone
// exceeds the cap, which the per-file limit already prevents.
func (p *SMSPlugin) pruneAttachmentCache() {
	entries, err := os.ReadDir(p.cacheDir)
	if err != nil {
		return
	}
	type cachedFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	var files []cachedFile
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, cachedFile{path: filepath.Join(p.cacheDir, entry.Name()), size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	if total <= maxSMSAttachmentCacheBytes {
		return
	}
	slices.SortFunc(files, func(a, b cachedFile) int {
		return a.modTime.Compare(b.modTime) // oldest first
	})
	for _, file := range files {
		if total <= maxSMSAttachmentCacheBytes {
			break
		}
		if err := os.Remove(file.path); err == nil {
			total -= file.size
		}
	}
}

// cleanFilename hardens attachment paths by delegating to the unified fsutil sanitizer.
func cleanFilename(name string) string {
	return fsutil.SanitizeFilename(name, "downloaded_attachment")
}
