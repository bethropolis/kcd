package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxFilenameBytes is the maximum allowed byte length for a filename, matching
// standard POSIX NAME_MAX.
const MaxFilenameBytes = 255

// DefaultFallbackFilename is used when a filename becomes empty after sanitization.
const DefaultFallbackFilename = "downloaded_file"

// SanitizeFilename hardens untrusted filenames: normalizes backslashes, strips
// directory traversal, drops control characters and leading dots, bounds byte
// length to 255 bytes on a rune boundary, and returns a fallback if empty.
// The fallback goes through the same sanitization: a caller-supplied value
// is not trusted more than the name itself.
func SanitizeFilename(name string, fallback ...string) string {
	fb := DefaultFallbackFilename
	if len(fallback) > 0 && fallback[0] != "" {
		fb = fallback[0]
	}
	if cleaned := sanitizeFilenameCore(name); cleaned != "" {
		return cleaned
	}
	if cleaned := sanitizeFilenameCore(fb); cleaned != "" {
		return cleaned
	}
	return DefaultFallbackFilename
}

func sanitizeFilenameCore(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == 0 {
			return -1
		}
		return r
	}, name)

	// Alternate space/dot trimming: " .hidden" must not survive with its
	// leading dot, and ". hidden" must not keep its space.
	for {
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(name), "."))
		if trimmed == name {
			break
		}
		name = trimmed
	}

	name = truncateFilename(name, MaxFilenameBytes)
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

// truncateFilename cuts s to at most limit bytes on a rune boundary.
func truncateFilename(s string, limit int) string {
	if limit < 0 {
		limit = 0
	}
	if len(s) <= limit {
		return s
	}
	boundary := limit
	for boundary > 0 && !utf8.RuneStart(s[boundary]) {
		boundary--
	}
	return strings.ToValidUTF8(s[:boundary], "")
}

// CreateUnique opens a new unique file in dir using O_CREATE|O_EXCL to prevent
// race conditions and overwriting between concurrent transfers.
func CreateUnique(dir, name string) (*os.File, string, error) {
	name = SanitizeFilename(name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)

	for counter := 0; counter < 10000; counter++ {
		candidate := name
		if counter > 0 {
			// Reserve room for the suffix: a 255-byte name plus "_1"
			// would overflow NAME_MAX and fail the transfer outright.
			suffix := fmt.Sprintf("_%d", counter)
			fitBase := truncateFilename(base, MaxFilenameBytes-len(ext)-len(suffix))
			candidate = fitBase + suffix + ext
		}
		fullPath := filepath.Join(dir, candidate)
		f, err := os.OpenFile(fullPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			return f, fullPath, nil
		}
		if os.IsExist(err) {
			continue
		}
		return nil, "", fmt.Errorf("fsutil: create unique file: %w", err)
	}

	return nil, "", fmt.Errorf("fsutil: exhausted unique filename attempts in %s", dir)
}

// EnsureUnique returns an available unique path in dir, creating an exclusive
// placeholder to eliminate race conditions between concurrent transfers.
func EnsureUnique(dir, name string) (string, error) {
	f, path, err := CreateUnique(dir, name)
	if err != nil {
		return "", err
	}
	_ = f.Close()
	return path, nil
}
