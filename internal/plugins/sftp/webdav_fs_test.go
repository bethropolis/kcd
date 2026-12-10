package sftp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/webdav"
)

type testWebDAVSFTPClient struct {
	root      string
	statCalls int
	readCalls int
	openCalls int
}

func (c *testWebDAVSFTPClient) local(name string) string {
	name = strings.TrimPrefix(name, "/storage/emulated/0")
	return filepath.Join(c.root, filepath.FromSlash(strings.TrimPrefix(name, "/")))
}

func (c *testWebDAVSFTPClient) Stat(name string) (os.FileInfo, error) {
	c.statCalls++
	return os.Stat(c.local(name))
}

func (c *testWebDAVSFTPClient) Lstat(name string) (os.FileInfo, error) {
	c.statCalls++
	return os.Lstat(c.local(name))
}

func (c *testWebDAVSFTPClient) ReadDir(name string) ([]os.FileInfo, error) {
	c.readCalls++
	entries, err := os.ReadDir(c.local(name))
	if err != nil {
		return nil, err
	}
	infos := make([]os.FileInfo, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		infos = append(infos, info)
	}
	return infos, nil
}

func (c *testWebDAVSFTPClient) Open(name string) (remoteFile, error) {
	c.openCalls++
	return os.Open(c.local(name))
}

func (c *testWebDAVSFTPClient) OpenFile(name string, flags int) (remoteWriteFile, error) {
	return os.OpenFile(c.local(name), flags, 0600)
}
func (c *testWebDAVSFTPClient) Mkdir(name string) error { return os.Mkdir(c.local(name), 0700) }
func (c *testWebDAVSFTPClient) Rename(oldName, newName string) error {
	return os.Rename(c.local(oldName), c.local(newName))
}
func (c *testWebDAVSFTPClient) PosixRename(oldName, newName string) error {
	return os.Rename(c.local(oldName), c.local(newName))
}
func (c *testWebDAVSFTPClient) Remove(name string) error    { return os.Remove(c.local(name)) }
func (c *testWebDAVSFTPClient) RemoveAll(name string) error { return os.RemoveAll(c.local(name)) }

func newTestWebDAVFS(t *testing.T) (*sftpWebDAVFS, *testWebDAVSFTPClient) {
	t.Helper()
	remoteRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(remoteRoot, "album"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, "cover.jpg"), []byte("cover-data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteRoot, ".DS_Store"), []byte("phone metadata"), 0600); err != nil {
		t.Fatal(err)
	}
	client := &testWebDAVSFTPClient{root: remoteRoot}
	fs, err := newSFTPWebDAVFS(client, "/storage/emulated/0")
	if err != nil {
		t.Fatal(err)
	}
	return fs, client
}

func newWritableTestWebDAVFS(t *testing.T) (*sftpWebDAVFS, *testWebDAVSFTPClient) {
	t.Helper()
	fs, client := newTestWebDAVFS(t)
	fs.readOnly = false
	return fs, client
}

func TestSFTPWebDAVFSStreamsRemoteFilesAndCachesMetadata(t *testing.T) {
	fs, remote := newTestWebDAVFS(t)
	now := time.Unix(1000, 0)
	fs.now = func() time.Time { return now }

	info, err := fs.Stat(context.Background(), "/cover.jpg")
	if err != nil {
		t.Fatal(err)
	}
	contentTyper, ok := info.(webdav.ContentTyper)
	if !ok {
		t.Fatal("stat result does not implement webdav.ContentTyper")
	}
	if contentType, err := contentTyper.ContentType(context.Background()); err != nil || contentType != "image/jpeg" {
		t.Fatalf("content type = %q, error = %v", contentType, err)
	}
	etager, ok := info.(webdav.ETager)
	if !ok {
		t.Fatal("stat result does not implement webdav.ETager")
	}
	if etag, err := etager.ETag(context.Background()); err != nil || etag == "" {
		t.Fatalf("ETag = %q, error = %v", etag, err)
	}
	if _, err := fs.Stat(context.Background(), "/cover.jpg"); err != nil {
		t.Fatal(err)
	}
	if remote.statCalls != 1 {
		t.Fatalf("remote stat calls = %d, want cached single call", remote.statCalls)
	}

	file, err := fs.OpenFile(context.Background(), "/cover.jpg", os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if _, err := io.Copy(&got, file); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if got.String() != "cover-data" || remote.openCalls != 1 {
		t.Fatalf("file contents = %q, remote opens = %d", got.String(), remote.openCalls)
	}

	entries, err := fs.readDir(fs.root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name() == ".DS_Store" || entries[1].Name() == ".DS_Store" {
		t.Fatalf("directory entries = %#v; Finder metadata should stay in memory", entries)
	}
	if remote.openCalls != 1 {
		t.Fatalf("directory listing opened remote files: %d opens", remote.openCalls)
	}
	if _, err := fs.readDir(fs.root); err != nil {
		t.Fatal(err)
	}
	if remote.readCalls != 1 {
		t.Fatalf("remote directory reads = %d, want cached single call", remote.readCalls)
	}
	now = now.Add(webDAVCacheTTL + time.Nanosecond)
	if _, err := fs.Stat(context.Background(), "/cover.jpg"); err != nil {
		t.Fatal(err)
	}
	if remote.statCalls != 2 {
		t.Fatalf("remote stat calls after expiry = %d, want 2", remote.statCalls)
	}
}

func TestSFTPWebDAVFSRejectsTraversalAndRemoteWrites(t *testing.T) {
	fs, remote := newTestWebDAVFS(t)
	for _, name := range []string{"../outside", "/album/../../outside", "a\\..\\outside"} {
		if _, err := fs.Stat(context.Background(), name); err == nil {
			t.Errorf("Stat(%q) unexpectedly succeeded", name)
		}
	}
	if _, err := fs.OpenFile(context.Background(), "/cover.jpg", os.O_WRONLY, 0); !errorsIsPermission(err) {
		t.Fatalf("remote write error = %v, want permission denied", err)
	}
	if err := fs.RemoveAll(context.Background(), "/cover.jpg"); !errorsIsPermission(err) {
		t.Fatalf("remote delete error = %v, want permission denied", err)
	}
	if remote.openCalls != 0 {
		t.Fatalf("read-only checks opened %d remote files", remote.openCalls)
	}
}

func TestSFTPWebDAVWritesCreateOverwriteAndMutate(t *testing.T) {
	fs, remote := newWritableTestWebDAVFS(t)
	ctx := context.Background()
	write := func(name, data string, flags int) {
		t.Helper()
		file, err := fs.OpenFile(ctx, name, flags, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(file, data); err != nil {
			t.Fatal(err)
		}
		if err = file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write("/new.txt", "new data", os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	write("/cover.jpg", "replacement", os.O_WRONLY|os.O_TRUNC)
	if data, err := os.ReadFile(filepath.Join(remote.root, "new.txt")); err != nil || string(data) != "new data" {
		t.Fatalf("created file = %q, error = %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(remote.root, "cover.jpg")); err != nil || string(data) != "replacement" {
		t.Fatalf("overwritten file = %q, error = %v", data, err)
	}
	if err := fs.Mkdir(ctx, "/album/new", 0700); err != nil {
		t.Fatal(err)
	}
	if err := fs.Rename(ctx, "/new.txt", "/album/new/moved.txt"); err != nil {
		t.Fatal(err)
	}
	if err := fs.RemoveAll(ctx, "/album/new/moved.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(remote.root, "album", "new", "moved.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted file still exists: %v", err)
	}
}

func TestSFTPWebDAVInterruptedUploadPreservesOriginal(t *testing.T) {
	fs, remote := newWritableTestWebDAVFS(t)
	state := new(webDAVTransferState)
	ctx := context.WithValue(context.Background(), webDAVTransferStateKey{}, state)
	file, err := fs.OpenFile(ctx, "/cover.jpg", os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "partial"); err != nil {
		t.Fatal(err)
	}
	state.fail(io.ErrUnexpectedEOF)
	if err := file.Close(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("incomplete upload close error = %v, want unexpected EOF", err)
	}
	if data, err := os.ReadFile(filepath.Join(remote.root, "cover.jpg")); err != nil || string(data) != "cover-data" {
		t.Fatalf("original after interrupted upload = %q, error = %v", data, err)
	}
	entries, err := os.ReadDir(remote.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".kcd-upload-") {
			t.Fatalf("staging file leaked: %s", entry.Name())
		}
	}
}

func TestSFTPWebDAVFSDoesNotFollowRemoteSymlinks(t *testing.T) {
	fs, remote := newTestWebDAVFS(t)
	external := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(external, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(remote.root, "escape.txt")); err != nil {
		t.Skipf("symlink setup unavailable: %v", err)
	}
	if _, err := fs.Stat(context.Background(), "/escape.txt"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("symlink stat error = %v, want permission denied", err)
	}
	entries, err := fs.readDir(fs.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == "escape.txt" {
			t.Fatal("directory listing exposed remote symlink")
		}
	}
}

func TestSFTPWebDAVFSFinderMetadataStaysInMemory(t *testing.T) {
	fs, remote := newTestWebDAVFS(t)
	handler := newReadOnlyWebDAVHandler(fs)
	probe := httptest.NewRecorder()
	handler.ServeHTTP(probe, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/._.", nil))
	if probe.Code != http.StatusOK || probe.Body.Len() != 0 {
		t.Fatalf("Finder /._. probe returned status %d and %q", probe.Code, probe.Body.String())
	}
	rootProbe, err := fs.Stat(context.Background(), "/._.")
	if err != nil || rootProbe.Size() != 0 {
		t.Fatalf("Finder root probe info = %v, error = %v", rootProbe, err)
	}
	file, err := fs.OpenFile(context.Background(), "/._.", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("AppleDouble")); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := fs.Stat(context.Background(), "/._.")
	if err != nil || info.Size() != int64(len("AppleDouble")) {
		t.Fatalf("Finder metadata info = %v, error = %v", info, err)
	}
	file, err = fs.OpenFile(context.Background(), "/._.", os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if string(data) != "AppleDouble" {
		t.Fatalf("metadata contents = %q", data)
	}
	if remote.statCalls != 0 || remote.openCalls != 0 {
		t.Fatalf("Finder metadata touched phone: stats=%d opens=%d", remote.statCalls, remote.openCalls)
	}
	if err := fs.RemoveAll(context.Background(), "/._."); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(remote.local("/._.")); !os.IsNotExist(err) {
		t.Fatalf("Finder probe was written to phone: %v", err)
	}
}

func TestReadOnlyWebDAVHandlerRejectsInfiniteDepth(t *testing.T) {
	fs, _ := newTestWebDAVFS(t)
	handler := newReadOnlyWebDAVHandler(fs)
	request := httptest.NewRequestWithContext(context.Background(), "PROPFIND", "/", nil)
	request.Header.Set("Depth", "Infinity")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("PROPFIND Depth: infinity status = %d, want %d", response.Code, http.StatusForbidden)
	}
	request = httptest.NewRequestWithContext(context.Background(), "PROPFIND", "/", strings.NewReader(`<D:propfind xmlns:D="DAV:"><D:allprop/></D:propfind>`))
	request.Header.Set("Depth", "1")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 207 {
		t.Fatalf("finite-depth PROPFIND status = %d, want 207: %s", response.Code, response.Body.String())
	}
}

func errorsIsPermission(err error) bool { return errors.Is(err, os.ErrPermission) }

func TestWebDAVFCachesStayBounded(t *testing.T) {
	fs, remote := newTestWebDAVFS(t)
	info, err := remote.Stat("/storage/emulated/0/cover.jpg")
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxWebDAVStatCacheEntries + 10 {
		fs.cacheStat("/storage/emulated/0/f"+strconv.Itoa(i), info)
	}
	fs.mu.Lock()
	statLen := len(fs.stat)
	fs.mu.Unlock()
	if statLen > maxWebDAVStatCacheEntries {
		t.Fatalf("stat cache = %d entries, want at most %d", statLen, maxWebDAVStatCacheEntries)
	}

	for i := range maxWebDAVDirCacheEntries + 10 {
		fs.cacheDir("/storage/emulated/0/d"+strconv.Itoa(i), nil)
	}
	fs.mu.Lock()
	dirLen := len(fs.dirs)
	fs.mu.Unlock()
	if dirLen > maxWebDAVDirCacheEntries {
		t.Fatalf("dir cache = %d entries, want at most %d", dirLen, maxWebDAVDirCacheEntries)
	}
}

func TestWebDAVFSRefusesOversizedImplicitCopy(t *testing.T) {
	fs, remote := newWritableTestWebDAVFS(t)
	bigPath := filepath.Join(remote.root, "big.bin")
	file, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(maxImplicitUploadCopyBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := fs.OpenFile(context.Background(), "/big.bin", os.O_RDWR, 0600); err == nil || !strings.Contains(err.Error(), "refusing to stage") {
		t.Fatalf("oversized implicit copy error = %v, want staged refusal", err)
	}
	entries, err := os.ReadDir(remote.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".kcd-upload-") {
			t.Fatalf("refused copy left staging file %q behind", entry.Name())
		}
	}
}
