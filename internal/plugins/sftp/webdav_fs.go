package sftp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/webdav"
)

const (
	webDAVCacheTTL          = 2 * time.Second
	finderFileLimit         = 2 << 20
	finderOverlayLimit      = 16 << 20
	webDAVInfiniteDepthText = "infinity"
)

type remoteFile interface {
	io.Reader
	io.Seeker
	io.Closer
}

type remoteWriteFile interface {
	remoteFile
	io.Writer
	Stat() (os.FileInfo, error)
}

type sftpFileSystemClient interface {
	Stat(string) (os.FileInfo, error)
	Lstat(string) (os.FileInfo, error)
	ReadDir(string) ([]os.FileInfo, error)
	Open(string) (remoteFile, error)
	OpenFile(string, int) (remoteWriteFile, error)
	Mkdir(string) error
	Rename(string, string) error
	PosixRename(string, string) error
	Remove(string) error
	RemoveAll(string) error
}

type sftpSessionFileSystemClient struct{ session *sftpSession }

func (c sftpSessionFileSystemClient) Stat(name string) (os.FileInfo, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.Stat(name)
}

func (c sftpSessionFileSystemClient) Lstat(name string) (os.FileInfo, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.Lstat(name)
}

func (c sftpSessionFileSystemClient) ReadDir(name string) ([]os.FileInfo, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.ReadDir(name)
}

func (c sftpSessionFileSystemClient) Open(name string) (remoteFile, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.Open(name)
}

func (c sftpSessionFileSystemClient) OpenFile(name string, flags int) (remoteWriteFile, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.OpenFile(name, flags)
}
func (c sftpSessionFileSystemClient) Mkdir(name string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.Mkdir(name)
}
func (c sftpSessionFileSystemClient) Rename(oldName, newName string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.Rename(oldName, newName)
}
func (c sftpSessionFileSystemClient) PosixRename(oldName, newName string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.PosixRename(oldName, newName)
}
func (c sftpSessionFileSystemClient) Remove(name string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.Remove(name)
}
func (c sftpSessionFileSystemClient) RemoveAll(name string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.RemoveAll(name)
}

type sftpWebDAVFS struct {
	client   sftpFileSystemClient
	root     string
	mu       sync.Mutex
	stat     map[string]statCacheEntry
	dirs     map[string]dirCacheEntry
	overlay  finderMetadataOverlay
	now      func() time.Time
	readOnly bool
	commitMu sync.Mutex
}

type statCacheEntry struct {
	info    os.FileInfo
	expires time.Time
}

type dirCacheEntry struct {
	entries []os.FileInfo
	expires time.Time
}

type cachedSFTPInfo struct {
	os.FileInfo
	contentType string
	etag        string
}

func (i cachedSFTPInfo) ContentType(context.Context) (string, error) { return i.contentType, nil }
func (i cachedSFTPInfo) ETag(context.Context) (string, error)        { return i.etag, nil }

func newSFTPWebDAVFS(client sftpFileSystemClient, root string, readOnly ...bool) (*sftpWebDAVFS, error) {
	if client == nil {
		return nil, errors.New("sftp: webdav requires an SFTP client")
	}
	if !path.IsAbs(root) || hasDotDotComponent(root) {
		return nil, fmt.Errorf("sftp: refusing invalid WebDAV root %q", root)
	}
	readOnlyMode := true
	if len(readOnly) > 0 {
		readOnlyMode = readOnly[0]
	}
	return &sftpWebDAVFS{
		client: client,
		root:   path.Clean(root),
		stat:   make(map[string]statCacheEntry),
		dirs:   make(map[string]dirCacheEntry),
		overlay: finderMetadataOverlay{
			files: make(map[string]finderMetadata),
		},
		now:      time.Now,
		readOnly: readOnlyMode,
	}, nil
}

func (fs *sftpWebDAVFS) Mkdir(ctx context.Context, name string, _ os.FileMode) error {
	if fs.readOnly {
		return os.ErrPermission
	}
	relative, remotePath, err := fs.resolve(name)
	if err != nil {
		return err
	}
	if relative == "" || isFinderMetadata(relative) {
		return os.ErrPermission
	}
	if err := fs.checkSafeParents(relative); err != nil {
		return err
	}
	if err := fs.client.Mkdir(remotePath); err != nil {
		return err
	}
	fs.invalidate(remotePath)
	return nil
}

func (fs *sftpWebDAVFS) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	relative, remotePath, err := fs.resolve(name)
	if err != nil {
		return nil, err
	}
	if isFinderMetadata(relative) {
		file, err := fs.overlay.open(relative, flag)
		if err == nil {
			fs.invalidate(remotePath)
		}
		return file, err
	}
	if flag == os.O_RDONLY {
		if err := fs.checkSafeParents(relative); err != nil {
			return nil, err
		}
		info, err := fs.Stat(ctx, name)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			entries, err := fs.readDir(remotePath)
			if err != nil {
				return nil, err
			}
			return &sftpWebDAVFile{info: info, entries: entries, state: transferState(ctx)}, nil
		}
		file, err := fs.client.Open(remotePath)
		if err != nil {
			return nil, err
		}
		return &sftpWebDAVFile{info: info, remote: file, state: transferState(ctx)}, nil
	}
	if fs.readOnly {
		return nil, os.ErrPermission
	}
	allowed := os.O_WRONLY | os.O_RDWR | os.O_CREATE | os.O_TRUNC | os.O_APPEND | os.O_EXCL
	if flag&^allowed != 0 || flag&(os.O_WRONLY|os.O_RDWR) == 0 {
		return nil, os.ErrPermission
	}
	if relative == "" || isFinderMetadata(relative) {
		return nil, os.ErrPermission
	}
	if err := fs.checkSafeParents(relative); err != nil {
		return nil, err
	}
	targetInfo, targetErr := fs.statWithoutFollowing(relative, remotePath)
	exists := targetErr == nil
	if targetErr != nil && !os.IsNotExist(targetErr) {
		return nil, targetErr
	}
	if !exists && flag&os.O_CREATE == 0 {
		return nil, os.ErrNotExist
	}
	if exists && targetInfo.IsDir() {
		return nil, os.ErrPermission
	}
	if exists && flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0 {
		return nil, os.ErrExist
	}
	tempPath, err := fs.uniqueSibling(remotePath, ".kcd-upload-")
	if err != nil {
		return nil, err
	}
	file, err := fs.client.OpenFile(tempPath, os.O_RDWR|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, err
	}
	if exists && flag&os.O_TRUNC == 0 {
		source, openErr := fs.client.Open(remotePath)
		if openErr != nil {
			_ = file.Close()
			_ = fs.client.Remove(tempPath)
			return nil, openErr
		}
		_, copyErr := io.Copy(file, source)
		closeSourceErr := source.Close()
		if copyErr == nil {
			copyErr = closeSourceErr
		}
		if copyErr != nil {
			_ = file.Close()
			_ = fs.client.Remove(tempPath)
			return nil, copyErr
		}
	}
	if flag&os.O_APPEND != 0 {
		if _, err = file.Seek(0, io.SeekEnd); err != nil {
			_ = file.Close()
			_ = fs.client.Remove(tempPath)
			return nil, err
		}
	}
	return &stagedUploadFile{fs: fs, file: file, tempPath: tempPath, targetPath: remotePath, ctx: ctx, state: transferState(ctx)}, nil
}

func (fs *sftpWebDAVFS) RemoveAll(_ context.Context, name string) error {
	relative, remotePath, err := fs.resolve(name)
	if err != nil {
		return err
	}
	if isFinderMetadata(relative) {
		fs.overlay.remove(relative)
		fs.invalidate(remotePath)
		return nil
	}
	if fs.readOnly {
		return os.ErrPermission
	}
	if relative == "" {
		return os.ErrPermission
	}
	if err := fs.checkSafeParents(relative); err != nil {
		return err
	}
	if _, err := fs.statWithoutFollowing(relative, remotePath); err != nil {
		return err
	}
	err = fs.client.RemoveAll(remotePath)
	if err == nil {
		fs.invalidate(remotePath)
	}
	return err
}

func (fs *sftpWebDAVFS) Rename(_ context.Context, oldName, newName string) error {
	oldRelative, oldPath, err := fs.resolve(oldName)
	if err != nil {
		return err
	}
	newRelative, newPath, err := fs.resolve(newName)
	if err != nil {
		return err
	}
	oldFinder, newFinder := isFinderMetadata(oldRelative), isFinderMetadata(newRelative)
	if oldFinder || newFinder {
		if fs.readOnly || !oldFinder || !newFinder {
			return os.ErrPermission
		}
		if err := fs.overlay.rename(oldRelative, newRelative); err != nil {
			return err
		}
		fs.invalidate(oldPath)
		fs.invalidate(newPath)
		return nil
	}
	if fs.readOnly || oldRelative == "" || newRelative == "" {
		return os.ErrPermission
	}
	if err := fs.checkSafeParents(oldRelative); err != nil {
		return err
	}
	if err := fs.checkSafeParents(newRelative); err != nil {
		return err
	}
	if _, err := fs.statWithoutFollowing(oldRelative, oldPath); err != nil {
		return err
	}
	if _, err := fs.statWithoutFollowing(newRelative, newPath); err == nil {
		if err = fs.client.PosixRename(oldPath, newPath); err != nil {
			return fmt.Errorf("sftp: atomic destination replacement unavailable: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	} else if err = fs.client.Rename(oldPath, newPath); err != nil {
		return err
	}
	fs.invalidate(oldPath)
	fs.invalidate(newPath)
	return nil
}

func (fs *sftpWebDAVFS) Stat(_ context.Context, name string) (os.FileInfo, error) {
	relative, remotePath, err := fs.resolve(name)
	if err != nil {
		return nil, err
	}
	if isFinderMetadata(relative) {
		return fs.overlay.stat(relative), nil
	}
	if info, ok := fs.cachedStat(remotePath); ok {
		return decorateFileInfo(info), nil
	}
	info, err := fs.statWithoutFollowing(relative, remotePath)
	if err != nil {
		return nil, err
	}
	fs.cacheStat(remotePath, info)
	return decorateFileInfo(info), nil
}

func (fs *sftpWebDAVFS) readDir(remotePath string) ([]os.FileInfo, error) {
	if entries, ok := fs.cachedDir(remotePath); ok {
		return entries, nil
	}
	entries, err := fs.client.ReadDir(remotePath)
	if err != nil {
		return nil, err
	}
	filtered := make([]os.FileInfo, 0, len(entries))
	for _, entry := range entries {
		if !isFinderMetadata(entry.Name()) && !strings.HasPrefix(entry.Name(), ".kcd-upload-") && !strings.HasPrefix(entry.Name(), ".kcd-backup-") && entry.Mode()&os.ModeSymlink == 0 {
			filtered = append(filtered, decorateFileInfo(entry))
		}
	}
	filtered = append(filtered, fs.overlay.children(strings.TrimPrefix(remotePath, fs.root))...)
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].Name() < filtered[j].Name() })
	fs.cacheDir(remotePath, filtered)
	return cloneFileInfos(filtered), nil
}

// statWithoutFollowing blocks symlinks below the selected volume because following one can escape the mounted root.
func (fs *sftpWebDAVFS) statWithoutFollowing(relative, remotePath string) (os.FileInfo, error) {
	if relative == "" {
		return fs.client.Stat(remotePath)
	}
	current := fs.root
	components := strings.Split(relative, "/")
	var info os.FileInfo
	for index, component := range components {
		current = path.Join(current, component)
		var err error
		info, err = fs.client.Lstat(current)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, os.ErrPermission
		}
		if index < len(components)-1 && !info.IsDir() {
			return nil, os.ErrNotExist
		}
	}
	return info, nil
}

func (fs *sftpWebDAVFS) resolve(name string) (relative, remotePath string, err error) {
	if strings.ContainsRune(name, '\x00') || strings.Contains(name, "\\") || hasDotDotComponent(name) {
		return "", "", fmt.Errorf("sftp: refusing unsafe WebDAV path %q", name)
	}
	clean := path.Clean("/" + strings.TrimPrefix(name, "/"))
	if clean == "/" {
		return "", fs.root, nil
	}
	relative = strings.TrimPrefix(clean, "/")
	return relative, path.Join(fs.root, relative), nil
}

func (fs *sftpWebDAVFS) checkSafeParents(relative string) error {
	if relative == "" {
		return nil
	}
	components := strings.Split(relative, "/")
	current := fs.root
	for i, component := range components {
		if i == len(components)-1 {
			break
		}
		current = path.Join(current, component)
		info, err := fs.client.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return os.ErrPermission
		}
		if !info.IsDir() {
			return os.ErrNotExist
		}
	}
	return nil
}

func (fs *sftpWebDAVFS) uniqueSibling(target, prefix string) (string, error) {
	for range 8 {
		var token [12]byte
		if _, err := rand.Read(token[:]); err != nil {
			return "", fmt.Errorf("sftp: generate temporary path: %w", err)
		}
		candidate := path.Join(path.Dir(target), prefix+hex.EncodeToString(token[:]))
		if _, err := fs.client.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("sftp: could not allocate a unique temporary path")
}

func hasDotDotComponent(name string) bool {
	for _, component := range strings.Split(name, "/") {
		if component == ".." {
			return true
		}
	}
	return false
}

func isFinderMetadata(name string) bool {
	base := path.Base(name)
	return base == ".DS_Store" || strings.HasPrefix(base, "._")
}

func decorateFileInfo(info os.FileInfo) os.FileInfo {
	if info == nil {
		return nil
	}
	typeName := "application/octet-stream"
	if info.IsDir() {
		typeName = "httpd/unix-directory"
	} else if detected := mime.TypeByExtension(path.Ext(info.Name())); detected != "" {
		typeName = detected
	}
	return cachedSFTPInfo{
		FileInfo:    info,
		contentType: typeName,
		etag:        fmt.Sprintf("\"%x-%x-%x\"", info.ModTime().UnixNano(), info.Size(), info.Mode()),
	}
}

func cloneFileInfos(entries []os.FileInfo) []os.FileInfo {
	return append([]os.FileInfo(nil), entries...)
}

func (fs *sftpWebDAVFS) cachedStat(name string) (os.FileInfo, bool) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	entry, ok := fs.stat[name]
	if !ok || !fs.now().Before(entry.expires) {
		delete(fs.stat, name)
		return nil, false
	}
	return entry.info, true
}

func (fs *sftpWebDAVFS) cacheStat(name string, info os.FileInfo) {
	fs.mu.Lock()
	fs.stat[name] = statCacheEntry{info: info, expires: fs.now().Add(webDAVCacheTTL)}
	fs.mu.Unlock()
}

func (fs *sftpWebDAVFS) cachedDir(name string) ([]os.FileInfo, bool) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	entry, ok := fs.dirs[name]
	if !ok || !fs.now().Before(entry.expires) {
		delete(fs.dirs, name)
		return nil, false
	}
	return cloneFileInfos(entry.entries), true
}

func (fs *sftpWebDAVFS) cacheDir(name string, entries []os.FileInfo) {
	fs.mu.Lock()
	fs.dirs[name] = dirCacheEntry{entries: cloneFileInfos(entries), expires: fs.now().Add(webDAVCacheTTL)}
	fs.mu.Unlock()
}

func (fs *sftpWebDAVFS) invalidate(name string) {
	fs.mu.Lock()
	for cached := range fs.stat {
		if cached == name || strings.HasPrefix(cached, strings.TrimSuffix(name, "/")+"/") {
			delete(fs.stat, cached)
		}
	}
	delete(fs.dirs, path.Dir(name))
	for cached := range fs.dirs {
		if strings.HasPrefix(cached, strings.TrimSuffix(name, "/")+"/") {
			delete(fs.dirs, cached)
		}
	}
	fs.mu.Unlock()
}

type sftpWebDAVFile struct {
	info    os.FileInfo
	remote  remoteFile
	entries []os.FileInfo
	offset  int
	state   *webDAVTransferState
}

func (f *sftpWebDAVFile) Close() error {
	if f.remote == nil {
		return nil
	}
	err := f.remote.Close()
	if err != nil && f.state != nil {
		f.state.fail(err)
	}
	return err
}

func (f *sftpWebDAVFile) Read(p []byte) (int, error) {
	if f.remote == nil {
		return 0, os.ErrInvalid
	}
	n, err := f.remote.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && f.state != nil {
		f.state.fail(err)
	}
	return n, err
}

func (f *sftpWebDAVFile) Seek(offset int64, whence int) (int64, error) {
	if f.remote == nil {
		if whence != io.SeekStart || offset < 0 {
			return 0, os.ErrInvalid
		}
		f.offset = int(offset)
		return offset, nil
	}
	return f.remote.Seek(offset, whence)
}

func (f *sftpWebDAVFile) Readdir(count int) ([]os.FileInfo, error) {
	if !f.info.IsDir() {
		return nil, os.ErrInvalid
	}
	if f.offset >= len(f.entries) {
		return nil, io.EOF
	}
	end := len(f.entries)
	if count > 0 && f.offset+count < end {
		end = f.offset + count
	}
	entries := cloneFileInfos(f.entries[f.offset:end])
	f.offset = end
	return entries, nil
}

func (f *sftpWebDAVFile) Stat() (os.FileInfo, error) { return f.info, nil }

func (*sftpWebDAVFile) Write([]byte) (int, error) { return 0, os.ErrPermission }

type stagedUploadFile struct {
	fs                   *sftpWebDAVFS
	file                 remoteWriteFile
	tempPath, targetPath string
	ctx                  context.Context
	state                *webDAVTransferState
	mu                   sync.Mutex
	closed               bool
	writeErr             error
}

func (f *stagedUploadFile) Read(p []byte) (int, error) { return f.file.Read(p) }
func (f *stagedUploadFile) Seek(off int64, whence int) (int64, error) {
	return f.file.Seek(off, whence)
}
func (f *stagedUploadFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (f *stagedUploadFile) Stat() (os.FileInfo, error)         { return f.file.Stat() }
func (f *stagedUploadFile) Write(p []byte) (int, error) {
	n, err := f.file.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		f.mu.Lock()
		if f.writeErr == nil {
			f.writeErr = err
		}
		f.mu.Unlock()
		if f.state != nil {
			f.state.fail(err)
		}
	}
	return n, err
}

func (f *stagedUploadFile) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return os.ErrClosed
	}
	f.closed = true
	writeErr := f.writeErr
	f.mu.Unlock()
	closeErr := f.file.Close()
	failErr := writeErr
	if failErr == nil {
		failErr = closeErr
	}
	if failErr == nil && f.state != nil {
		failErr = f.state.err()
	}
	if failErr == nil {
		failErr = f.ctx.Err()
	}
	if failErr != nil {
		return f.abort(failErr)
	}
	if err := f.fs.commitUpload(f.tempPath, f.targetPath); err != nil {
		return f.abort(err)
	}
	return nil
}

func (f *stagedUploadFile) abort(cause error) error {
	if err := f.fs.client.Remove(f.tempPath); err != nil && !os.IsNotExist(err) {
		return errors.Join(cause, fmt.Errorf("sftp: remove incomplete upload: %w", err))
	}
	f.fs.invalidate(f.targetPath)
	return cause
}

func (fs *sftpWebDAVFS) commitUpload(tempPath, targetPath string) error {
	fs.commitMu.Lock()
	defer fs.commitMu.Unlock()
	targetInfo, err := fs.client.Lstat(targetPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	exists := err == nil
	if exists {
		if targetInfo.Mode()&os.ModeSymlink != 0 || targetInfo.IsDir() {
			return os.ErrPermission
		}
		if err := fs.client.PosixRename(tempPath, targetPath); err != nil {
			return fmt.Errorf("sftp: atomic overwrite unavailable; original file preserved: %w", err)
		}
	} else if err := fs.client.Rename(tempPath, targetPath); err != nil {
		return err
	}
	fs.invalidate(targetPath)
	return nil
}

type webDAVTransferState struct {
	mu      sync.Mutex
	failure error
}
type webDAVTransferStateKey struct{}

func transferState(ctx context.Context) *webDAVTransferState {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.Value(webDAVTransferStateKey{}).(*webDAVTransferState)
	return state
}
func (s *webDAVTransferState) fail(err error) {
	if s == nil || err == nil {
		return
	}
	s.mu.Lock()
	if s.failure == nil {
		s.failure = err
	}
	s.mu.Unlock()
}
func (s *webDAVTransferState) err() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failure
}

type trackedRequestBody struct {
	io.ReadCloser
	state *webDAVTransferState
}

func (b trackedRequestBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		b.state.fail(err)
	}
	return n, err
}

type finderMetadata struct {
	data    []byte
	modTime time.Time
}

type finderMetadataOverlay struct {
	mu    sync.RWMutex
	files map[string]finderMetadata
	total int
}

func (o *finderMetadataOverlay) stat(name string) os.FileInfo {
	o.mu.RLock()
	file, ok := o.files[name]
	o.mu.RUnlock()
	if !ok {
		file.modTime = time.Unix(0, 0)
	}
	return decorateFileInfo(metadataFileInfo{name: path.Base(name), size: int64(len(file.data)), modTime: file.modTime})
}

func (o *finderMetadataOverlay) open(name string, flag int) (webdav.File, error) {
	if !isFinderMetadata(name) {
		return nil, os.ErrInvalid
	}
	writable := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0
	if flag&^(os.O_RDONLY|os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND|os.O_EXCL) != 0 {
		return nil, os.ErrPermission
	}
	o.mu.Lock()
	file, exists := o.files[name]
	if flag&os.O_EXCL != 0 && flag&os.O_CREATE != 0 && exists {
		o.mu.Unlock()
		return nil, os.ErrExist
	}
	if !exists {
		file.modTime = time.Now()
	}
	if flag&os.O_TRUNC != 0 {
		o.total -= len(file.data)
		file.data = nil
		file.modTime = time.Now()
	}
	o.files[name] = file
	o.mu.Unlock()
	return &finderMemoryFile{overlay: o, name: name, offset: func() int64 {
		if flag&os.O_APPEND != 0 {
			return int64(len(file.data))
		}
		return 0
	}(), writable: writable}, nil
}

func (o *finderMetadataOverlay) children(directory string) []os.FileInfo {
	prefix := strings.Trim(path.Clean("/"+directory), "/")
	if prefix != "" {
		prefix += "/"
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	entries := make([]os.FileInfo, 0)
	for name, file := range o.files {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		child := strings.TrimPrefix(name, prefix)
		if child == "" || strings.Contains(child, "/") {
			continue
		}
		entries = append(entries, decorateFileInfo(metadataFileInfo{name: child, size: int64(len(file.data)), modTime: file.modTime}))
	}
	return entries
}

func (o *finderMetadataOverlay) remove(name string) {
	o.mu.Lock()
	if file, ok := o.files[name]; ok {
		o.total -= len(file.data)
		delete(o.files, name)
	}
	o.mu.Unlock()
}

func (o *finderMetadataOverlay) rename(oldName, newName string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	file, ok := o.files[oldName]
	if !ok {
		return os.ErrNotExist
	}
	if _, exists := o.files[newName]; exists {
		return os.ErrExist
	}
	delete(o.files, oldName)
	o.files[newName] = file
	return nil
}

type finderMemoryFile struct {
	overlay  *finderMetadataOverlay
	name     string
	offset   int64
	writable bool
}

func (f *finderMemoryFile) Close() error { return nil }

func (f *finderMemoryFile) Read(p []byte) (int, error) {
	f.overlay.mu.RLock()
	file := f.overlay.files[f.name]
	if f.offset >= int64(len(file.data)) {
		f.overlay.mu.RUnlock()
		return 0, io.EOF
	}
	n := copy(p, file.data[f.offset:])
	f.offset += int64(n)
	f.overlay.mu.RUnlock()
	return n, nil
}

func (f *finderMemoryFile) Write(p []byte) (int, error) {
	if !f.writable {
		return 0, os.ErrPermission
	}
	f.overlay.mu.Lock()
	defer f.overlay.mu.Unlock()
	file := f.overlay.files[f.name]
	end := f.offset + int64(len(p))
	if end < f.offset || end > finderFileLimit {
		return 0, fmt.Errorf("sftp: Finder metadata file exceeds %d-byte limit", finderFileLimit)
	}
	newSize := int(end)
	if newSize > len(file.data) && overlayTotalWithSize(f.overlay.total, len(file.data), newSize) > finderOverlayLimit {
		return 0, fmt.Errorf("sftp: Finder metadata overlay exceeds %d-byte limit", finderOverlayLimit)
	}
	if newSize > len(file.data) {
		file.data = append(file.data, make([]byte, newSize-len(file.data))...)
	}
	n := copy(file.data[f.offset:end], p)
	f.offset += int64(n)
	f.overlay.total = overlayTotalWithSize(f.overlay.total, len(f.overlay.files[f.name].data), len(file.data))
	file.modTime = time.Now()
	f.overlay.files[f.name] = file
	return n, nil
}

func (f *finderMemoryFile) Seek(offset int64, whence int) (int64, error) {
	f.overlay.mu.RLock()
	size := int64(len(f.overlay.files[f.name].data))
	f.overlay.mu.RUnlock()
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = f.offset + offset
	case io.SeekEnd:
		next = size + offset
	default:
		return 0, os.ErrInvalid
	}
	if next < 0 || next > finderFileLimit {
		return 0, os.ErrInvalid
	}
	f.offset = next
	return next, nil
}

func (f *finderMemoryFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }

func (f *finderMemoryFile) Stat() (os.FileInfo, error) {
	info := f.overlay.stat(f.name)
	if info == nil {
		return nil, os.ErrNotExist
	}
	return info, nil
}

func overlayTotalWithSize(total, oldSize, newSize int) int {
	return total - oldSize + newSize
}

type metadataFileInfo struct {
	name    string
	size    int64
	modTime time.Time
}

func (i metadataFileInfo) Name() string       { return i.name }
func (i metadataFileInfo) Size() int64        { return i.size }
func (metadataFileInfo) Mode() os.FileMode    { return 0600 }
func (i metadataFileInfo) ModTime() time.Time { return i.modTime }
func (metadataFileInfo) IsDir() bool          { return false }
func (metadataFileInfo) Sys() any             { return nil }

func newReadOnlyWebDAVHandler(fs *sftpWebDAVFS) http.Handler { return newWebDAVHandler(fs, true) }

func newWebDAVHandler(fs *sftpWebDAVFS, readOnly bool) http.Handler {
	handler := &webdav.Handler{FileSystem: fs, LockSystem: webdav.NewMemLS()}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" && strings.EqualFold(strings.TrimSpace(r.Header.Get("Depth")), webDAVInfiniteDepthText) {
			http.Error(w, "infinite-depth PROPFIND is not supported", http.StatusForbidden)
			return
		}
		if readOnly {
			w.Header().Set("Allow", "OPTIONS, GET, HEAD, PROPFIND, LOCK, UNLOCK")
		}
		state := new(webDAVTransferState)
		r.Body = trackedRequestBody{ReadCloser: r.Body, state: state}
		ctx := context.WithValue(r.Context(), webDAVTransferStateKey{}, state)
		handler.ServeHTTP(w, r.WithContext(ctx))
	})
}
