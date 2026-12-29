package contacts

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
)

// coerceTimestamp parses Android's string timestamps as well as numbers;
// garbage yields 0, forcing re-fetch (safe) over false "unchanged".
func coerceTimestamp(raw json.RawMessage) int64 {
	var asAny any
	if err := json.Unmarshal(raw, &asAny); err != nil {
		return 0
	}
	switch v := asAny.(type) {
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0
		}
		return n
	case float64:
		if v < 0 {
			return 0
		}
		return int64(v)
	default:
		return 0
	}
}

// handleUIDsResponse diffs the phone's list against cache: delete stale,
// request new/changed vCards. dev.Send is channel-safe across goroutines.
func (p *ContactsPlugin) handleUIDsResponse(dev device.Peer, body []byte) {
	deviceID := dev.ID()

	// Cache diff under lock; the vCard request round below does network
	// I/O and must not hold it.
	toFetch, added, updated, deleted := func() ([]string, int, int, int) {
		p.mu.Lock()
		defer p.mu.Unlock()

		var raw map[string]json.RawMessage
		if err := json.Unmarshal(body, &raw); err != nil {
			p.logger.Debug("contacts: malformed uids response", log.Error(err))
			return nil, 0, 0, 0
		}
		uidsRaw, ok := raw["uids"]
		if !ok {
			p.logger.Debug("contacts: uids response without uids key")
			return nil, 0, 0, 0
		}
		var uids []string
		if err := json.Unmarshal(uidsRaw, &uids); err != nil {
			p.logger.Debug("contacts: malformed uids list", log.Error(err))
			return nil, 0, 0, 0
		}
		if len(uids) > maxContactUIDs {
			p.logger.Warn("contacts: uids response exceeds cap, refusing",
				log.Int("count", len(uids)))
			return nil, 0, 0, 0
		}

		dir, err := p.deviceDir(deviceID)
		if err != nil {
			p.logger.Warn("contacts: bad device dir", log.Error(err))
			return nil, 0, 0, 0
		}
		idx := loadIndex(dir)

		seen := make(map[string]bool, len(uids))
		var toFetch []string
		var added, updated int
		for _, uid := range uids {
			if uid == "" {
				continue
			}
			seen[uid] = true
			ts := coerceTimestamp(raw[uid])
			entry, known := idx[uid]
			if !known {
				added++
				toFetch = append(toFetch, uid)
			} else if entry.Timestamp != ts || !entry.Fetched {
				// !Fetched with a matching timestamp means an earlier
				// fetch was skipped/failed after the stamp was recorded;
				// retry regardless of stamp equality or the contact is
				// lost until the phone-side entry changes.
				updated++
				toFetch = append(toFetch, uid)
			}
			// Record the authoritative timestamp now (the vCards round
			// carries no stamps); the summary fields arrive with the vCard.
			entry.Timestamp = ts
			idx[uid] = entry
		}

		// Delete contacts the phone dropped — but never on an empty list to protect
		// against a phone that has not granted contacts permission or returned a
		// transient empty response. To explicitly purge local contacts, use contacts_clear.
		var deleted int
		if len(uids) > 0 {
			for uid := range idx {
				if !seen[uid] {
					if path, err := contactPath(dir, uid); err == nil {
						_ = os.Remove(path)
					}
					delete(idx, uid)
					deleted++
				}
			}
		}
		if err := saveIndex(dir, idx); err != nil {
			p.logger.Warn("contacts: failed to save index", log.Error(err))
		}
		return toFetch, added, updated, deleted
	}()

	if len(toFetch) > 0 {
		if err := p.requestVCards(dev, toFetch); err != nil {
			p.logger.Warn("contacts: failed to request vcards",
				log.String("device_id", deviceID),
				log.Error(err))
		}
	}
	p.emit(deviceID, map[string]any{
		"phase":   "uids",
		"added":   added,
		"updated": updated,
		"deleted": deleted,
		"pending": len(toFetch),
	})
}

// handleVCardsResponse stores one .vcf per UID, refreshes the index, and
// reports counts (never contact content) on the event bus.
func (p *ContactsPlugin) handleVCardsResponse(deviceID string, body []byte) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		p.logger.Debug("contacts: malformed vcards response", log.Error(err))
		return
	}
	uidsRaw, ok := raw["uids"]
	if !ok {
		p.logger.Debug("contacts: vcards response without uids key")
		return
	}
	var uids []string
	if err := json.Unmarshal(uidsRaw, &uids); err != nil {
		p.logger.Debug("contacts: malformed vcards uids list", log.Error(err))
		return
	}
	if len(uids) > maxContactUIDs {
		p.logger.Warn("contacts: vcards response exceeds cap, refusing",
			log.Int("count", len(uids)))
		return
	}

	// Capture the forget generation before deviceDir recreates the cache
	// directory: an unpair landing before or during this sync must abort
	// it instead of resurrecting the wiped address book.
	gen := p.forgetGeneration(deviceID)
	dir, err := p.deviceDir(deviceID)
	if err != nil {
		p.logger.Warn("contacts: bad device dir", log.Error(err))
		return
	}
	if p.forgottenSince(deviceID, gen) {
		_ = os.RemoveAll(dir)
		p.logger.Debug("contacts: sync aborted, device forgotten during sync", log.String("device_id", deviceID))
		return
	}

	// Phase 1 (no lock): validate and write vCard files. Holding mu across
	// up to maxSyncBytes of disk writes serialized every device and
	// blocked List/ForgetDevice for the duration.
	storedEntries := make(map[string]indexEntry)
	var stored, skipped int
	var total int64
	for _, uid := range uids {
		if uid == "" {
			continue
		}
		vRaw, ok := raw[uid]
		if !ok {
			continue
		}
		var vcard string
		if err := json.Unmarshal(vRaw, &vcard); err != nil {
			p.logger.Debug("contacts: non-string vcard, skipping",
				log.String("uid", sanitizeUID(uid)))
			skipped++
			continue
		}
		if len(vcard) > maxVCardBytes {
			p.logger.Warn("contacts: oversized vcard, skipping",
				log.String("uid", sanitizeUID(uid)),
				log.Int("bytes", len(vcard)))
			skipped++
			continue
		}
		total += int64(len(vcard))
		if total > maxSyncBytes {
			p.logger.Warn("contacts: sync exceeds total cap, stopping")
			break
		}
		path, err := contactPath(dir, uid)
		if err != nil {
			skipped++
			continue
		}
		if err := writeFileAtomic(path, []byte(vcard)); err != nil {
			p.logger.Warn("contacts: failed to store vcard", log.Error(err))
			skipped++
			continue
		}
		name, phones, emails := parseVCard(vcard)
		storedEntries[uid] = indexEntry{Name: name, Phones: phones, Emails: emails}
		stored++
	}

	// Phase 2 (locked): merge into the index. The vCards round carries no
	// per-UID stamps — keep the timestamp from the uids round.
	p.mu.Lock()
	if p.forgetGen[deviceID] != gen {
		p.mu.Unlock()
		p.logger.Debug("contacts: sync aborted before merge, device forgotten during sync", log.String("device_id", deviceID))
		return
	}
	idx := loadIndex(dir)
	for uid, fetched := range storedEntries {
		entry := idx[uid]
		entry.Fetched = true
		entry.Name = fetched.Name
		entry.Phones = fetched.Phones
		entry.Emails = fetched.Emails
		idx[uid] = entry
	}
	if err := saveIndex(dir, idx); err != nil {
		p.logger.Warn("contacts: failed to save index", log.Error(err))
	}
	p.mu.Unlock()

	p.emit(deviceID, map[string]any{
		"phase":   "vcards",
		"stored":  stored,
		"skipped": skipped,
	})
}
