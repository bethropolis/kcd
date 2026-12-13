package clipboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/log"
)

func useImageCacheDir(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", base)
	return filepath.Join(base, "kcd", "clipboard")
}

func imageDirEntries(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	return entries
}

const fakePNG = "\x89PNG\r\n\x1a\nfake-png-bytes"

func TestHasTextType(t *testing.T) {
	tests := []struct {
		name  string
		types []string
		want  bool
	}{
		{name: "empty", types: nil, want: false},
		{name: "image only", types: []string{"image/png"}, want: false},
		{name: "html with image", types: []string{"text/html", "image/png"}, want: false},
		{name: "html only", types: []string{"text/html"}, want: false},
		{name: "other text subtype with image", types: []string{"text/calendar", "image/png"}, want: false},
		{name: "plain with image", types: []string{"text/plain", "image/png"}, want: true},
		{name: "plain charset with image", types: []string{"text/plain;charset=utf-8", "image/png"}, want: true},
		{name: "plain only", types: []string{"text/plain;charset=utf-8"}, want: true},
		{name: "utf8 string", types: []string{"UTF8_STRING", "image/png"}, want: true},
		{name: "string", types: []string{"STRING"}, want: true},
		{name: "text", types: []string{"TEXT"}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasTextType(tt.types); got != tt.want {
				t.Fatalf("hasTextType(%v) = %t, want %t", tt.types, got, tt.want)
			}
		})
	}
}

func TestHasTextWaylandBrowserCopyImage(t *testing.T) {
	_ = useImageCacheDir(t)
	p := NewClipboardPlugin(nil, log.Nop(), false)
	setProbe(t, p, func() (clipboardBackend, string) { return backendWayland, "wayland-1" })
	shimWith(t, "wl-paste", `#!/bin/sh
case "$1" in
  --list-types) printf 'text/html\nimage/png\n' ;;
  --type) printf '\211PNG\r\n\032\nfake-png-bytes' ;;
  *) echo 'no suitable type' >&2; exit 1 ;;
esac
`)

	// text/html alongside image/png must not suppress the image path.
	hasText, err := p.HasText(context.Background())
	if err != nil {
		t.Fatalf("HasText: %v", err)
	}
	if hasText {
		t.Fatal("text/html + image/png reported as having text")
	}
	path, cleanup, mime, err := p.ReadImage(context.Background())
	if err != nil {
		t.Fatalf("ReadImage: %v", err)
	}
	defer cleanup()
	if mime != "image/png" {
		t.Fatalf("mime = %q, want image/png", mime)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != fakePNG {
		t.Fatalf("image content = %q, want fake png bytes", content)
	}
}

func TestHasTextWaylandPlainTextWithImage(t *testing.T) {
	_ = useImageCacheDir(t)
	p := NewClipboardPlugin(nil, log.Nop(), false)
	setProbe(t, p, func() (clipboardBackend, string) { return backendWayland, "wayland-1" })
	shimWith(t, "wl-paste", "#!/bin/sh\nprintf 'text/plain;charset=utf-8\\nimage/png\\n'\n")

	hasText, err := p.HasText(context.Background())
	if err != nil {
		t.Fatalf("HasText: %v", err)
	}
	if !hasText {
		t.Fatal("text/plain + image/png not reported as having text")
	}
}

func TestReadImageWaylandImageOnlyClipboard(t *testing.T) {
	dir := useImageCacheDir(t)
	p := NewClipboardPlugin(nil, log.Nop(), false)
	setProbe(t, p, func() (clipboardBackend, string) { return backendWayland, "wayland-1" })
	shimWith(t, "wl-paste", `#!/bin/sh
case "$1" in
  --list-types) printf 'image/png\n' ;;
  --type) printf '\211PNG\r\n\032\nfake-png-bytes' ;;
  *) echo 'no suitable type' >&2; exit 1 ;;
esac
`)

	// Image-only clipboard: no text type, and detection must not error or
	// invalidate the backend (the text reader would have done both).
	hasText, err := p.HasText(context.Background())
	if err != nil {
		t.Fatalf("HasText: %v", err)
	}
	if hasText {
		t.Fatal("image-only clipboard reported as having text")
	}

	path, cleanup, mime, err := p.ReadImage(context.Background())
	if err != nil {
		t.Fatalf("ReadImage: %v", err)
	}
	defer cleanup()
	if mime != "image/png" {
		t.Fatalf("mime = %q, want image/png", mime)
	}
	if filepath.Dir(path) != dir {
		t.Fatalf("path = %q, want under %q", path, dir)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != fakePNG {
		t.Fatalf("image content = %q, want fake png bytes", content)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v, want 0700", dirInfo.Mode().Perm())
	}
	if backend, _ := p.getBackend(); backend != backendWayland {
		t.Fatalf("backend invalidated after image read: %v", backend)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove %q (stat err %v)", path, err)
	}
	// Cleanup is idempotent.
	cleanup()
}

func TestReadImageWaylandNoImage(t *testing.T) {
	_ = useImageCacheDir(t)
	p := NewClipboardPlugin(nil, log.Nop(), false)
	setProbe(t, p, func() (clipboardBackend, string) { return backendWayland, "wayland-1" })
	shimWith(t, "wl-paste", "#!/bin/sh\nprintf 'text/plain;charset=utf-8\\n'\n")

	if _, _, _, err := p.ReadImage(context.Background()); !errors.Is(err, ErrNoImage) {
		t.Fatalf("ReadImage err = %v, want ErrNoImage", err)
	}
	hasText, err := p.HasText(context.Background())
	if err != nil || !hasText {
		t.Fatalf("HasText = %t, %v; want true, nil", hasText, err)
	}
}

func TestReadImageWaylandOversize(t *testing.T) {
	dir := useImageCacheDir(t)
	p := NewClipboardPlugin(nil, log.Nop(), false)
	setProbe(t, p, func() (clipboardBackend, string) { return backendWayland, "wayland-1" })
	shimWith(t, "wl-paste", "#!/bin/sh\ncase \"$1\" in\n  --list-types) printf 'image/png\\n' ;;\n  --type) exec /bin/dd if=/dev/zero bs=1024 count=70000 2>/dev/null ;;\nesac\n")

	_, _, _, err := p.ReadImage(context.Background())
	if !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("ReadImage err = %v, want ErrImageTooLarge", err)
	}
	// Overflow deletes the temp file even though cappedWriter rejects
	// the whole chunk: no clipboard-* file may remain.
	entries := imageDirEntries(t, dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "clipboard-") {
			t.Fatalf("oversize image left file behind: %q", entry.Name())
		}
	}
	if len(entries) != 0 {
		t.Fatalf("oversize image left files behind: %v", entries)
	}
}

func TestReadImageSendToggleOff(t *testing.T) {
	_ = useImageCacheDir(t)
	p := NewClipboardPlugin(nil, log.Nop(), false)
	p.SetPolicy(true, false)
	setProbe(t, p, func() (clipboardBackend, string) { return backendWayland, "wayland-1" })
	shimWith(t, "wl-paste", "#!/bin/sh\nprintf 'image/png\\n'\n")

	_, _, _, err := p.ReadImage(context.Background())
	if !errors.Is(err, ErrSendingDisabled) {
		t.Fatalf("ReadImage err = %v, want ErrSendingDisabled when send toggle is off", err)
	}
	if errors.Is(err, ErrNoImage) {
		t.Fatalf("ReadImage err = %v, must not also match ErrNoImage", err)
	}
}

func TestReadImageX11(t *testing.T) {
	_ = useImageCacheDir(t)
	p := NewClipboardPlugin(nil, log.Nop(), false)
	setProbe(t, p, func() (clipboardBackend, string) { return backendX11, "" })
	shimWith(t, "xclip", `#!/bin/sh
for a in "$@"; do
  if [ "$a" = "TARGETS" ]; then printf 'image/jpeg\n'; exit 0; fi
done
printf 'fake-jpeg-bytes'
`)

	hasText, err := p.HasText(context.Background())
	if err != nil || hasText {
		t.Fatalf("HasText = %t, %v; want false, nil", hasText, err)
	}
	path, cleanup, mime, err := p.ReadImage(context.Background())
	if err != nil {
		t.Fatalf("ReadImage: %v", err)
	}
	defer cleanup()
	if mime != "image/jpeg" || !strings.HasSuffix(path, ".jpg") {
		t.Fatalf("mime/path = %q/%q, want image/jpeg/*.jpg", mime, path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "fake-jpeg-bytes" {
		t.Fatalf("content = %q", content)
	}
}

func TestReadImageDarwin(t *testing.T) {
	_ = useImageCacheDir(t)
	p := NewClipboardPlugin(nil, log.Nop(), false)
	setProbe(t, p, func() (clipboardBackend, string) { return backendDarwin, "" })
	shimWith(t, "pbpaste", "#!/bin/sh\nexit 0\n")
	shimWith(t, "osascript", `#!/bin/sh
for a in "$@"; do
  if [ "$a" = "clipboard info" ]; then printf '«class PNGf», 123 bytes\n'; exit 0; fi
done
for last; do :; done
printf '\211PNG\r\n\032\nfake-png-bytes' > "$last"
`)

	hasText, err := p.HasText(context.Background())
	if err != nil || hasText {
		t.Fatalf("HasText = %t, %v; want false, nil", hasText, err)
	}
	path, cleanup, mime, err := p.ReadImage(context.Background())
	if err != nil {
		t.Fatalf("ReadImage: %v", err)
	}
	defer cleanup()
	if mime != "image/png" || !strings.HasSuffix(path, ".png") {
		t.Fatalf("mime/path = %q/%q, want image/png/*.png", mime, path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != fakePNG {
		t.Fatalf("content = %q, want fake png bytes", content)
	}
}

func TestSweepStaleImages(t *testing.T) {
	dir := useImageCacheDir(t)
	if _, err := ImageCacheDir(); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "clipboard-20000101-000000.png")
	fresh := filepath.Join(dir, "clipboard-29991231-235959.png")
	other := filepath.Join(dir, "keep.txt")
	for _, path := range []string{old, fresh, other} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	twoHoursAgo := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, twoHoursAgo, twoHoursAgo); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, twoHoursAgo, twoHoursAgo); err != nil {
		t.Fatal(err)
	}

	SweepStaleImages(log.Nop())

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("stale image not swept (stat err %v)", err)
	}
	for _, path := range []string{fresh, other} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%q should survive sweep: %v", path, err)
		}
	}
}
