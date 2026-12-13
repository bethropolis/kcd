package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

// ErrNoImage reports that the clipboard holds no image.
var ErrNoImage = errors.New("clipboard: no image on clipboard")

// ErrImageTooLarge reports that the clipboard image exceeds the size cap.
var ErrImageTooLarge = errors.New("clipboard: image too large")

// ErrSendingDisabled reports that the clipboard send toggle is off.
var ErrSendingDisabled = errors.New("clipboard: sending disabled")

// maxClipboardImageBytes bounds streamed clipboard images. Screenshots are
// a few MiB; the cap stops a broken tool from filling the cache dir.
const maxClipboardImageBytes int64 = 64 << 20

// clipboardImageTimeout bounds image subprocesses. Converting a clipboard
// image (notably macOS PNGf) is slower than the 2 s text reads.
const clipboardImageTimeout = 10 * time.Second

// staleClipboardImageAge is when a leftover temp image is swept at daemon
// start: long enough that no legitimate transfer outlives it.
const staleClipboardImageAge = time.Hour

var imageMimePreference = []string{"image/png", "image/jpeg", "image/bmp", "image/tiff"}

var imageExtensions = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/bmp":  "bmp",
	"image/tiff": "tiff",
}

// HasText reports whether the clipboard holds a text type, without reading
// its content. It exists so image-only clipboards never reach the text
// readers, which error on them.
func (p *ClipboardPlugin) HasText(ctx context.Context) (bool, error) {
	backend, _ := p.getBackend()
	switch backend {
	case backendWayland, backendX11:
		types, err := p.listClipboardTypes(ctx, backend)
		if err != nil {
			return false, err
		}
		return hasTextType(types), nil
	case backendDarwin:
		return p.readClipboard() != "", nil
	default:
		return false, fmt.Errorf("clipboard: no clipboard tool available")
	}
}

// ReadImage writes the clipboard image, if any, to a private temp file and
// returns its path, an idempotent cleanup, and the image MIME type.
func (p *ClipboardPlugin) ReadImage(ctx context.Context) (string, func(), string, error) {
	p.mu.Lock()
	send := p.send
	p.mu.Unlock()
	if !send {
		return "", nil, "", ErrSendingDisabled
	}
	switch backend, _ := p.getBackend(); backend {
	case backendWayland, backendX11:
		return p.readImageLinux(ctx, backend)
	case backendDarwin:
		return p.readImageDarwin(ctx)
	default:
		return "", nil, "", fmt.Errorf("clipboard: no clipboard tool available")
	}
}

func (p *ClipboardPlugin) readImageLinux(ctx context.Context, backend clipboardBackend) (string, func(), string, error) {
	types, err := p.listClipboardTypes(ctx, backend)
	if err != nil {
		return "", nil, "", err
	}
	mime := pickImageMime(types)
	if mime == "" {
		return "", nil, "", ErrNoImage
	}
	file, path, err := createClipboardImageFile(imageExtensions[mime])
	if err != nil {
		return "", nil, "", err
	}
	cleanup := removeOnce(path)
	fail := func(err error) (string, func(), string, error) {
		cleanup()
		return "", nil, "", err
	}

	var cmd *exec.Cmd
	if backend == backendWayland {
		cmd = p.clipboardCmd("wl-paste", "--type", mime)
	} else {
		cmd = p.clipboardCmd("xclip", "-selection", "clipboard", "-t", mime, "-o")
	}
	tctx, cancel := context.WithTimeout(ctx, clipboardImageTimeout)
	defer cancel()
	timed := exec.CommandContext(tctx, cmd.Path, cmd.Args[1:]...)
	timed.Env = cmd.Env
	timed.WaitDelay = capKillDelay(cmd.WaitDelay)
	capped := &cappedWriter{w: file, remaining: maxClipboardImageBytes}
	timed.Stdout = capped
	var stderr bytes.Buffer
	timed.Stderr = &cappedWriter{w: &stderr, remaining: 4096}
	if err := timed.Run(); err != nil {
		if capped.overflow {
			return fail(fmt.Errorf("%w: exceeds %d bytes", ErrImageTooLarge, maxClipboardImageBytes))
		}
		return fail(fmt.Errorf("clipboard: read image: %w", err))
	}
	if capped.overflow {
		return fail(fmt.Errorf("%w: exceeds %d bytes", ErrImageTooLarge, maxClipboardImageBytes))
	}
	if err := file.Close(); err != nil {
		return fail(err)
	}
	if capped.written == 0 {
		return fail(ErrNoImage)
	}
	p.logger.Debug("clipboard: image read", log.String("file", filepath.Base(path)), log.Int64("bytes", capped.written))
	return path, cleanup, mime, nil
}

func (p *ClipboardPlugin) readImageDarwin(ctx context.Context) (string, func(), string, error) {
	info, err := p.runImageTool(ctx, p.clipboardCmd("osascript", "-e", "clipboard info"))
	if err != nil || (!strings.Contains(info, "PNGf") && !strings.Contains(info, "TIFF")) {
		return "", nil, "", ErrNoImage
	}
	// PNGf is requested even for TIFF clipboards: the system converts.
	file, path, err := createClipboardImageFile(imageExtensions["image/png"])
	if err != nil {
		return "", nil, "", err
	}
	_ = file.Close()
	cleanup := removeOnce(path)
	fail := func(err error) (string, func(), string, error) {
		cleanup()
		return "", nil, "", err
	}
	// The temp path travels as argv, never interpolated into script text:
	// a path is data, not code.
	cmd := p.clipboardCmd("osascript",
		"-e", "on run argv",
		"-e", "set p to item 1 of argv",
		"-e", "set f to open for access (POSIX file p) with write permission",
		"-e", "write (the clipboard as «class PNGf») to f",
		"-e", "close access f",
		"-e", "end run",
		"--", path)
	if _, err := p.runImageTool(ctx, cmd); err != nil {
		return fail(fmt.Errorf("clipboard: read image: %w", err))
	}
	stat, err := os.Stat(path)
	if err != nil {
		return fail(err)
	}
	if stat.Size() > maxClipboardImageBytes {
		return fail(fmt.Errorf("%w: %d bytes exceeds %d", ErrImageTooLarge, stat.Size(), maxClipboardImageBytes))
	}
	if stat.Size() == 0 {
		return fail(ErrNoImage)
	}
	p.logger.Debug("clipboard: image read", log.String("file", filepath.Base(path)), log.Int64("bytes", stat.Size()))
	return path, cleanup, "image/png", nil
}

// listClipboardTypes returns the clipboard's advertised types for the
// Linux backends. A no-selection failure yields an empty list, not an error.
func (p *ClipboardPlugin) listClipboardTypes(ctx context.Context, backend clipboardBackend) ([]string, error) {
	var cmd *exec.Cmd
	if backend == backendWayland {
		cmd = p.clipboardCmd("wl-paste", "--list-types")
	} else {
		cmd = p.clipboardCmd("xclip", "-selection", "clipboard", "-t", "TARGETS", "-o")
	}
	out, err := p.runImageTool(ctx, cmd)
	if err != nil {
		if isNoSelection(err) {
			return nil, nil
		}
		return nil, err
	}
	var types []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			types = append(types, line)
		}
	}
	return types, nil
}

// Only plain text counts: browsers offer text/html alongside image/png on
// "Copy image", and counting html as text would suppress the image path.
func hasTextType(types []string) bool {
	for _, t := range types {
		if strings.HasPrefix(t, "text/plain") || t == "UTF8_STRING" || t == "STRING" || t == "TEXT" {
			return true
		}
	}
	return false
}

func pickImageMime(types []string) string {
	for _, mime := range imageMimePreference {
		for _, t := range types {
			if t == mime {
				return mime
			}
		}
	}
	return ""
}

// runImageTool runs a bounded image subprocess and returns its stdout.
// Unlike runClipboard it never invalidates the backend: an image probe
// failure must not break text sync either.
func (p *ClipboardPlugin) runImageTool(ctx context.Context, cmd *exec.Cmd) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, clipboardImageTimeout)
	defer cancel()
	timed := exec.CommandContext(tctx, cmd.Path, cmd.Args[1:]...)
	timed.Env = cmd.Env
	timed.WaitDelay = capKillDelay(cmd.WaitDelay)
	var stderr bytes.Buffer
	timed.Stderr = &cappedWriter{w: &stderr, remaining: 4096}
	out, err := timed.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
	}
	return string(out), err
}

// cappedWriter errors once more than the cap would be written; the
// subprocess stdout copy then stops and the context kills the tool.
type cappedWriter struct {
	w         io.Writer
	remaining int64
	written   int64
	overflow  bool
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.remaining {
		c.overflow = true
		return 0, ErrImageTooLarge
	}
	n, err := c.w.Write(p)
	c.written += int64(n)
	c.remaining -= int64(n)
	return n, err
}

// ImageCacheDir returns (creating if needed) the private directory that
// holds clipboard image temp files. XDG_CACHE_HOME is honored on every
// platform (os.UserCacheDir ignores it on macOS).
func ImageCacheDir() (string, error) {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		var err error
		base, err = os.UserCacheDir()
		if err != nil {
			return "", err
		}
	}
	dir := filepath.Join(base, "kcd", "clipboard")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if info, err := os.Stat(dir); err == nil && info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func createClipboardImageFile(ext string) (*os.File, string, error) {
	dir, err := ImageCacheDir()
	if err != nil {
		return nil, "", err
	}
	stamp := time.Now().Format("20060102-150405")
	for attempt := 0; ; attempt++ {
		name := "clipboard-" + stamp + "." + ext
		if attempt > 0 {
			name = fmt.Sprintf("clipboard-%s-%d.%s", stamp, attempt+1, ext)
		}
		path := filepath.Join(dir, name)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			return file, path, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
	}
}

// removeOnce returns an idempotent cleanup deleting path.
func removeOnce(path string) func() {
	var once sync.Once
	return func() {
		once.Do(func() { _ = os.Remove(path) })
	}
}

// SweepStaleImages removes clipboard temp images older than the stale age.
// One-shot at daemon start: an interrupted transfer's file holds private
// clipboard content and must not linger.
func SweepStaleImages(logger log.Logger) {
	dir, err := ImageCacheDir()
	if err != nil {
		logger.Debug("clipboard: stale image sweep unavailable", log.Error(err))
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		logger.Debug("clipboard: stale image sweep unavailable", log.Error(err))
		return
	}
	cutoff := time.Now().Add(-staleClipboardImageAge)
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "clipboard-") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err == nil {
			removed++
		}
	}
	if removed > 0 {
		logger.Info("clipboard: removed stale clipboard images", log.Int("count", removed))
	}
}
