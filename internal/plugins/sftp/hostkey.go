package sftp

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/bethropolis/kcd/internal/config"
	"golang.org/x/crypto/ssh"
)

// hostKeyStateVersion is bumped only if the on-disk shape changes in a way
// older binaries cannot read; an unknown version fails closed instead of
// silently discarding trust.
const hostKeyStateVersion = 1

const hostKeyStoreFilename = "sftp_host_keys.json"

type hostKeyPin struct {
	// PublicKey is the base64 wire-format key, compared byte-for-byte so the
	// fingerprint format cannot change the decision.
	PublicKey   string `json:"publicKey"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
}

type hostKeyState struct {
	Version int                   `json:"version"`
	Devices map[string]hostKeyPin `json:"devices"`
}

// hostKeyStore persists one SSH host-key pin per paired KDE Connect device.
// The SFTP password is never written here.
type hostKeyStore struct {
	path string
	mu   sync.Mutex
}

func newHostKeyStore(path string) *hostKeyStore {
	return &hostKeyStore{path: path}
}

// defaultHostKeyStorePath keeps host-key trust next to devices.json so both
// share the same XDG state directory, instance override, and backup policy.
func defaultHostKeyStorePath() string {
	return filepath.Join(config.StateDir(), hostKeyStoreFilename)
}

// verify compares key with the saved pin, or enrolls it on first use. A
// mismatch or any persistence failure is returned as an error so the SSH
// handshake fails closed; a failed handshake never overwrites the saved pin.
func (s *hostKeyStore) verify(deviceID string, key ssh.PublicKey) (bool, error) {
	if deviceID == "" {
		return false, errors.New("sftp: refusing to pin an SSH host key for an empty device ID")
	}
	if key == nil {
		return false, errors.New("sftp: refusing to pin an empty SSH host key")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	state, err := s.loadLocked()
	if err != nil {
		return false, err
	}

	offered := key.Marshal()
	if pin, ok := state.Devices[deviceID]; ok {
		saved, err := base64.StdEncoding.DecodeString(pin.PublicKey)
		if err != nil || len(saved) == 0 {
			return false, fmt.Errorf("sftp: saved SSH host key for device %s is corrupt", deviceID)
		}
		if subtle.ConstantTimeCompare(saved, offered) != 1 {
			return false, fmt.Errorf(
				"sftp: SSH host key for device %s changed (pinned %s, offered %s); if this is a deliberate phone reinstall or key rotation, unpair and pair again",
				deviceID, pin.Fingerprint, ssh.FingerprintSHA256(key),
			)
		}
		return false, nil
	}

	state.Devices[deviceID] = hostKeyPin{
		PublicKey:   base64.StdEncoding.EncodeToString(offered),
		KeyType:     key.Type(),
		Fingerprint: ssh.FingerprintSHA256(key),
	}
	if err := s.saveLocked(state); err != nil {
		return false, fmt.Errorf("sftp: persist SSH host key for device %s: %w", deviceID, err)
	}
	return true, nil
}

// reset removes a device's pin. It is called only for an explicit unpair, not
// for a failed mount or an ordinary disconnect.
func (s *hostKeyStore) reset(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// An unpair for a device that never enrolled a key must not create the
	// state file or its directory as a side effect.
	if _, err := os.Stat(s.path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("sftp: inspect SSH host-key pins: %w", err)
	}
	state, err := s.loadLocked()
	if err != nil {
		return err
	}
	if _, ok := state.Devices[deviceID]; !ok {
		return nil
	}
	delete(state.Devices, deviceID)
	return s.saveLocked(state)
}

func (s *hostKeyStore) loadLocked() (hostKeyState, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return hostKeyState{Version: hostKeyStateVersion, Devices: make(map[string]hostKeyPin)}, nil
		}
		return hostKeyState{}, fmt.Errorf("sftp: read SSH host-key pins: %w", err)
	}

	var state hostKeyState
	if err := json.Unmarshal(data, &state); err != nil {
		return hostKeyState{}, fmt.Errorf("sftp: parse SSH host-key pins: %w", err)
	}
	if state.Version != hostKeyStateVersion {
		return hostKeyState{}, fmt.Errorf("sftp: unsupported SSH host-key pin file version %d", state.Version)
	}
	// A missing or null map can be a truncated/damaged write. Treating it as
	// empty would silently drop every trusted pin and enroll the next key.
	if state.Devices == nil {
		return hostKeyState{}, errors.New("sftp: SSH host-key pin file has no devices map")
	}
	return state, nil
}

// saveLocked follows the devices.json convention: temp file, fsync, rename,
// then fsync the directory so a crash cannot leave a half-written pin file.
func (s *hostKeyStore) saveLocked(state hostKeyState) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("sftp: create host-key state directory %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("sftp: marshal SSH host-key pins: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".sftp-host-keys-*")
	if err != nil {
		return fmt.Errorf("sftp: create temp host-key file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("sftp: write host-key pins: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sftp: sync host-key pins: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("sftp: close host-key pins: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("sftp: rename host-key pins: %w", err)
	}
	dirFile, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("sftp: open host-key state directory %s: %w", dir, err)
	}
	defer dirFile.Close()
	if err := dirFile.Sync(); err != nil {
		return fmt.Errorf("sftp: sync host-key state directory %s: %w", dir, err)
	}
	return nil
}
