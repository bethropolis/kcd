package mpris

import (
	"fmt"
	"hash/fnv"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

// Decoded-art bounds: rasters above 2048x2048 (16 MiB RGBA worst case)
// are rejected, never cached.

// maxAlbumArtBytes caps inbound album art payloads (matches the 5 MiB
// limit in the KDE Connect reference AlbumArtCache).
const maxAlbumArtBytes = 5 * 1024 * 1024

// maxArtDimension/maxArtPixels bound decoded album art: rasters above
// 2048x2048 (16 MiB RGBA worst case) are rejected, never cached.
const (
	maxArtDimension = 2048
	maxArtPixels    = 2048 * 2048
)

// maxArtCacheFiles bounds the on-disk cache. Exceeding it clears the
// directory, mirroring the reference implementation's startup purge.
const maxArtCacheFiles = 500

// ArtCache resolves kdeconnect:/ art URIs to local file:// URLs, streaming
// phone bytes into $XDG_CACHE_HOME/kcd/art/.
type ArtCache struct {
	dir      string
	mu       sync.RWMutex
	resolved map[string]string // raw albumArtUrl -> file:// path
}

// NewArtCache creates the cache directory and returns an empty cache.
func NewArtCache(logger log.Logger, cacheDirs ...string) *ArtCache {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = filepath.Join(os.TempDir(), "kcd-cache")
	}
	dir := filepath.Join(base, "kcd", "art")
	if len(cacheDirs) > 0 && cacheDirs[0] != "" {
		dir = cacheDirs[0]
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		logger.Warn("mpris: failed to create album art cache dir",
			log.String("path", dir), log.Error(err))
	}
	purgeArtCacheDir(dir, logger)
	return &ArtCache{
		dir:      dir,
		resolved: make(map[string]string),
	}
}

// purgeArtCacheDir clears the cache when it grows past maxArtCacheFiles.
func purgeArtCacheDir(dir string, logger log.Logger) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	if len(entries) <= maxArtCacheFiles {
		return
	}
	logger.Debug("mpris: clearing oversized album art cache",
		log.Int("files", len(entries)))
	for _, e := range entries {
		if !e.IsDir() {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// Dir returns the on-disk cache directory.
func (c *ArtCache) Dir() string {
	return c.dir
}

func isSafeCacheKey(key string) bool {
	if len(key) == 0 || len(key) > 64 {
		return false
	}
	for i := 0; i < len(key); i++ {
		char := key[i]
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9':
		case char == '-' || char == '_':
		default:
			return false
		}
	}
	return true
}

// Key derives the cache filename stem: the kdeArtHash parameter when present,
// otherwise FNV-1a of the full URI.
func (c *ArtCache) Key(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil {
		if h := u.Query().Get("kdeArtHash"); isSafeCacheKey(h) {
			return h
		}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(rawURL))
	return strconv.FormatUint(uint64(h.Sum32()), 10)
}

func (c *ArtCache) safePath(key, ext string) (string, error) {
	dst := filepath.Join(c.dir, key+ext)
	rel, err := filepath.Rel(c.dir, dst)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) || filepath.Dir(rel) != "." {
		return "", fmt.Errorf("artcache: path traversal rejected")
	}
	return dst, nil
}

// Resolve returns a file:// URL for a cached album art URI, or "" when
// the art has not been downloaded (or is still in flight).
func (c *ArtCache) Resolve(rawURL string) string {
	if !strings.HasPrefix(rawURL, "kdeconnect:/") {
		return ""
	}
	c.mu.RLock()
	path, ok := c.resolved[rawURL]
	c.mu.RUnlock()
	if ok {
		return path
	}

	// Disk fallback: a previously cached file survives a daemon restart.
	pattern, err := c.safePath(c.Key(rawURL), ".*")
	if err != nil {
		return ""
	}
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return ""
	}
	path = "file://" + matches[0]
	c.mu.Lock()
	c.boundResolvedLocked()
	c.resolved[rawURL] = path
	c.mu.Unlock()
	return path
}

// Commit bounds and sanitizes art before caching: dimensions gate allocation,
// and the cache holds a fresh JPEG re-encode, never peer bytes with chunks.
func (c *ArtCache) Commit(rawURL, tmpPath string) (string, error) {
	defer os.Remove(tmpPath)

	f, err := os.Open(tmpPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// Header only: no raster allocation yet.
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return "", fmt.Errorf("artcache: bad image header: %w", err)
	}
	w, h := int64(cfg.Width), int64(cfg.Height)
	if w <= 0 || h <= 0 || w > maxArtDimension || h > maxArtDimension || w*h > maxArtPixels {
		return "", fmt.Errorf("artcache: dimensions rejected: %dx%d", cfg.Width, cfg.Height)
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	// Full decode is dimension-gated above; Go skips ancillary text chunks
	// rather than retaining them. Re-encoding strips whatever survives for
	// downstream decoders that do retain them.
	img, _, err := image.Decode(f)
	if err != nil {
		return "", fmt.Errorf("artcache: decode failed: %w", err)
	}

	dst, err := c.safePath(c.Key(rawURL), ".jpg")
	if err != nil {
		return "", err
	}
	// Encode to a temp file in the cache dir, sync, then rename: readers
	// resolving this art must never observe a truncated JPEG mid-write.
	out, err := os.CreateTemp(c.dir, ".commit-*")
	if err != nil {
		return "", err
	}
	tmpName := out.Name()
	cleanup := func() {
		_ = out.Close()
		_ = os.Remove(tmpName)
	}
	if err := jpeg.Encode(out, img, &jpeg.Options{Quality: 85}); err != nil {
		cleanup()
		return "", fmt.Errorf("artcache: re-encode failed: %w", err)
	}
	if err := out.Sync(); err != nil {
		cleanup()
		return "", fmt.Errorf("artcache: sync failed: %w", err)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("artcache: close failed: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("artcache: commit failed: %w", err)
	}

	c.enforceCap()

	fileURL := "file://" + dst
	c.mu.Lock()
	c.boundResolvedLocked()
	c.resolved[rawURL] = fileURL
	c.mu.Unlock()
	return fileURL, nil
}

// boundResolvedLocked caps the in-memory resolution map. Entries are
// re-resolvable from disk, so clearing wholesale is safe. Caller holds mu.
func (c *ArtCache) boundResolvedLocked() {
	if len(c.resolved) > 2*maxArtCacheFiles {
		clear(c.resolved)
	}
}

// enforceCap deletes oldest cached files (and their resolved entries)
// until the cache holds at most maxArtCacheFiles files. Called at commit
// time, not only at startup, so a long-lived daemon cannot grow past it.
func (c *ArtCache) enforceCap() {
	entries, err := os.ReadDir(c.dir)
	if err != nil || len(entries) <= maxArtCacheFiles {
		return
	}
	type cachedArt struct {
		path    string
		modTime time.Time
	}
	var files []cachedArt
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, cachedArt{path: filepath.Join(c.dir, entry.Name()), modTime: info.ModTime()})
	}
	slices.SortFunc(files, func(a, b cachedArt) int {
		return a.modTime.Compare(b.modTime) // oldest first
	})
	deleted := make(map[string]bool)
	for i := 0; len(files)-i > maxArtCacheFiles && i < len(files); i++ {
		if err := os.Remove(files[i].path); err == nil {
			deleted[files[i].path] = true
		}
	}
	if len(deleted) == 0 {
		return
	}
	c.mu.Lock()
	for rawURL, fileURL := range c.resolved {
		if deleted[strings.TrimPrefix(fileURL, "file://")] {
			delete(c.resolved, rawURL)
		}
	}
	c.mu.Unlock()
}
