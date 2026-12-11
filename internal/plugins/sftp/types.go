package sftp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
)

// SftpPlugin handles KDE Connect SFTP negotiation and optional sshfs mounting.
type SftpPlugin struct {
	cfg         config.SFTPConfig
	bus         *events.Bus
	logger      log.Logger
	mu          sync.RWMutex
	lastBody    map[string]SftpBody
	deviceNames map[string]string
	pending     map[string]chan sftpResult
	mountPoints map[string]string // deviceID -> local mountPoint path
	// mountReadOnly records the mode each mount was created with, so a later
	// --ro request against an existing mount can report what it actually is.
	mountReadOnly map[string]bool
	// warnedDirs records mount directories the document-folder warning has
	// already fired for, so it is logged once per location per run.
	warnedDirs        map[string]bool
	bluetoothNotified map[string]bool
	mountPIDs         map[string]int // deviceID -> sshfs PID for graceful shutdown
	runSSHFS          func(ctx context.Context, args []string, password, mountPoint, deviceID string) error
	sshAuthenticate   func(ctx context.Context, deviceID string, body SftpBody) error
	nativeMounts      map[string]*nativeMount
	// unmounts coalesces concurrent releases for one device. A wedged network
	// filesystem can hold umount indefinitely, and without this the disconnect
	// cleanup and a user retry would race each other.
	unmounts map[string]*unmountCall
	// mounts coalesces concurrent mount attempts for one device, mirroring
	// unmounts: two overlapping mounts would each create a session and
	// server, and the second map registration would orphan the first.
	mounts   map[string]*mountCall
	hostKeys *hostKeyStore
}

// hostKeyPins returns the per-device SSH host-key pin store, creating it on
// first use so a plugin that never pins a key does not touch the state file.
func (p *SftpPlugin) hostKeyPins() *hostKeyStore {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.hostKeys == nil {
		p.hostKeys = newHostKeyStore(defaultHostKeyStorePath())
	}
	return p.hostKeys
}

// SftpBody matches the body of a kdeconnect.sftp packet sent by the Android app.
type SftpBody struct {
	ServerRunning *bool       `json:"serverRunning,omitempty"`
	IP            string      `json:"ip"`
	Port          json.Number `json:"port"`
	User          string      `json:"user"`
	// Password is intentionally not logged.
	Password string `json:"password"`
	// Path is the primary storage root (the volume path, or "/" with several
	// volumes for legacy); prefer MultiPaths as the authoritative list.
	Path string `json:"path"`
	// MultiPaths lists all available storage root paths on the device
	// (e.g. internal storage, SD card). Populated by Android API 30+.
	MultiPaths []string `json:"multiPaths,omitempty"`
	// PathNames provides human-readable labels for each path in MultiPaths.
	PathNames []string `json:"pathNames,omitempty"`
	// ErrorMessage is set when the device cannot start the SFTP server
	// (e.g. missing storage permissions).
	ErrorMessage string `json:"errorMessage,omitempty"`
}

type sftpResult struct {
	body SftpBody
	err  error
}

// StorageVolume describes a single browsable storage root on the device.
type StorageVolume struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// SftpInfo holds cached SFTP details; Password stays empty unless asked for,
// omitempty keeping it out of the JSON so masked never reads as passwordless.
type SftpInfo struct {
	IP       string          `json:"ip"`
	Port     json.Number     `json:"port"`
	User     string          `json:"user"`
	Password string          `json:"password,omitempty"`
	Path     string          `json:"path"`
	Volumes  []StorageVolume `json:"volumes,omitempty"`

	// Mounted/MountPoint let clients render a toggle without inspecting the
	// host's mount table.
	Mounted    bool   `json:"mounted"`
	MountPoint string `json:"mountPoint,omitempty"`
}

// mountPointFor derives the mount path per device (identifiable after a
// restart); empty MountDir means the default, never a tmp dir.
func (p *SftpPlugin) mountPointFor(deviceID string) string {
	baseDir := p.cfg.MountDir
	if baseDir == "" {
		baseDir = config.DefaultMountDir()
	}
	return confinedMountPath(baseDir, "kcd-sftp-"+deviceID)
}

// legacyMountPointFor is where mounts lived before the default moved; they
// outlive the daemon, so Unmount must still find and release them.
func legacyMountPointFor(deviceID string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return confinedMountPath(filepath.Join(home, "Downloads", "kcd", "mnt"), "kcd-sftp-"+deviceID)
}

func confinedMountPath(baseDir, child string) string {
	base, err := filepath.Abs(baseDir)
	if err != nil {
		return ""
	}
	target := filepath.Join(base, child)
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ""
	}
	return target
}
