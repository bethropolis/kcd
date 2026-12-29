package contacts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// cacheDir resolves the cache dir for a device without creating it.
// The device ID comes from our own registry, but confine defensively.
func (p *ContactsPlugin) cacheDir(deviceID string) (string, error) {
	safe := sanitizeUID(deviceID)
	if safe == "" {
		return "", fmt.Errorf("contacts: unusable device id")
	}
	dir := filepath.Join(p.baseDir, safe)
	if rel, err := filepath.Rel(p.baseDir, dir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("contacts: device dir escapes cache")
	}
	return dir, nil
}

// deviceDir returns the cache dir for a device, creating it (0700).
func (p *ContactsPlugin) deviceDir(deviceID string) (string, error) {
	dir, err := p.cacheDir(deviceID)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("contacts: create dir: %w", err)
	}
	return dir, nil
}

// contactPath resolves the vcf file for a UID inside dir, confined to dir.
func contactPath(dir, uid string) (string, error) {
	safe := sanitizeUID(uid)
	if safe == "" {
		return "", fmt.Errorf("contacts: unusable uid")
	}
	path := filepath.Join(dir, safe+".vcf")
	if rel, err := filepath.Rel(dir, path); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("contacts: uid escapes cache")
	}
	return path, nil
}

// loadIndex reads the sidecar index (missing file = empty cache, not error).
func loadIndex(dir string) map[string]indexEntry {
	idx := make(map[string]indexEntry)
	data, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		return idx
	}
	_ = json.Unmarshal(data, &idx)
	if idx == nil {
		idx = make(map[string]indexEntry)
	}
	return idx
}

// writeFileAtomic writes data via temp file + sync + rename (0600), so a
// crash mid-write never leaves a torn .vcf that List would parse as real.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".vcf-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// saveIndex persists the sidecar index atomically (0600), so a crash never
// leaves a half-written JSON file for List to discard.
func saveIndex(dir string, idx map[string]indexEntry) error {
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".index-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(dir, "index.json"))
}

// List returns cached summaries sorted by name, skipping pending fetches;
// empty means never synced (unknown), never zero contacts.
func (p *ContactsPlugin) List(deviceID string) []ContactSummary {
	p.mu.Lock()
	defer p.mu.Unlock()

	dir, err := p.cacheDir(deviceID)
	if err != nil {
		return nil
	}
	idx := loadIndex(dir)
	out := make([]ContactSummary, 0, len(idx))
	for uid, entry := range idx {
		if !entry.Fetched {
			continue
		}
		out = append(out, ContactSummary{
			UID:       uid,
			Name:      entry.Name,
			Phones:    entry.Phones,
			Emails:    entry.Emails,
			Timestamp: entry.Timestamp,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].UID < out[j].UID
	})
	return out
}

// ForgetDevice deletes a device's cached contacts. Called on unpair:
// revoked trust drops the address book; re-pair re-syncs from scratch.
func (p *ContactsPlugin) ForgetDevice(deviceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.forgetGen == nil {
		p.forgetGen = make(map[string]uint64)
	}
	p.forgetGen[deviceID]++

	dir, err := p.cacheDir(deviceID)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("contacts: forget device: %w", err)
	}
	return nil
}

// forgetGeneration returns the current forget generation for a device.
func (p *ContactsPlugin) forgetGeneration(deviceID string) uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.forgetGen[deviceID]
}

// forgottenSince reports whether ForgetDevice ran after gen was captured.
func (p *ContactsPlugin) forgottenSince(deviceID string, gen uint64) bool {
	return p.forgetGeneration(deviceID) != gen
}
