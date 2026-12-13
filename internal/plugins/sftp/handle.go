package sftp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func (p *SftpPlugin) Handle(_ context.Context, dev device.Peer, pkt *protocol.Packet) error {
	if pkt.Type == "kdeconnect.sftp" && device.PeerUsesBluetooth(dev) {
		// The phone may advertise SFTP credentials on every connect. There is
		// no reachable TCP endpoint over the native Bluetooth transport, so
		// ignore it quietly instead of surfacing an error the user cannot act on.
		p.mu.Lock()
		notified := p.bluetoothNotified[dev.ID()]
		p.bluetoothNotified[dev.ID()] = true
		p.mu.Unlock()
		if !notified {
			p.logger.Debug("ignoring SFTP negotiation over Bluetooth",
				log.String("device_id", dev.ID()))
		}
		return nil
	}
	var body SftpBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return err
	}
	// The transport already drops non-pair packets from unpaired devices;
	// this is the plugin's own guarantee that credentials are never cached
	// for a device whose pairing was revoked.
	if dev.State() != device.StatePaired {
		p.logger.Debug("sftp: ignoring SFTP packet from unpaired device", log.String("device_id", dev.ID()))
		return nil
	}

	if body.ErrorMessage != "" {
		p.mu.Lock()
		delete(p.lastBody, dev.ID())
		p.mu.Unlock()
		p.failPending(dev.ID(), fmt.Errorf("sftp: phone could not start server: %s", body.ErrorMessage))
		p.logger.Warn("sftp: server error from device",
			log.String("device_id", dev.ID()),
			log.String("error", body.ErrorMessage),
		)
		if p.bus != nil {
			p.bus.Publish(events.TypeSftpMount, dev.ID(), map[string]interface{}{
				"error": body.ErrorMessage,
			})
		}
		return nil
	}
	if body.ServerRunning != nil && !*body.ServerRunning {
		// A status-only packet must not erase still-valid cached credentials;
		// wake any waiter with an actionable error instead.
		p.failPending(dev.ID(), errors.New("sftp: phone reports its SFTP server is not running"))
		return nil
	}
	if !credentialsComplete(body) {
		p.failPending(dev.ID(), errors.New("sftp: phone returned incomplete SFTP credentials"))
		return nil
	}

	p.mu.Lock()
	p.lastBody[dev.ID()] = body
	pending := p.pending[dev.ID()]
	p.mu.Unlock()
	if pending != nil {
		select {
		case pending <- sftpResult{body: body}:
		default:
		}
	}

	safeURI := fmt.Sprintf("sftp://%s@%s:%s%s", body.User, body.IP, body.Port.String(), body.Path)
	p.logger.Info("SFTP server available", log.String("uri", safeURI))

	evtPayload := map[string]interface{}{
		"uri":  safeURI,
		"ip":   body.IP,
		"port": body.Port.String(),
		"user": body.User,
		"path": body.Path,
	}
	if len(body.MultiPaths) > 0 {
		volumes := make([]map[string]string, 0, len(body.MultiPaths))
		for i, mp := range body.MultiPaths {
			name := mp
			if i < len(body.PathNames) {
				name = body.PathNames[i]
			}
			volumes = append(volumes, map[string]string{"name": name, "path": mp})
		}
		evtPayload["volumes"] = volumes
	}

	if p.bus != nil {
		p.bus.Publish(events.TypeSftpMount, dev.ID(), evtPayload)
	}

	return nil
}

func (p *SftpPlugin) failPending(deviceID string, err error) {
	p.mu.Lock()
	pending := p.pending[deviceID]
	p.mu.Unlock()
	if pending == nil {
		return
	}
	select {
	case pending <- sftpResult{err: err}:
	default:
	}
}

func credentialsComplete(body SftpBody) bool {
	port, err := strconv.Atoi(body.Port.String())
	return err == nil && body.IP != "" && port > 0 && port <= 65535 && body.User != "" && body.Password != ""
}

// mountIsReadOnly reports whether the device's existing mount is read-only.
// False for a mount kcd did not create or no longer tracks.
