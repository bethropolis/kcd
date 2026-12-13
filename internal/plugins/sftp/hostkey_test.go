package sftp

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func testHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

func readHostKeyState(t *testing.T, path string) hostKeyState {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state hostKeyState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

// authorizeAndCommit is the successful-handshake path: authorize the key,
// then persist a first-use pin.
func authorizeAndCommit(store *hostKeyStore, deviceID string, key ssh.PublicKey) (bool, error) {
	commit, enrolled, err := store.authorize(deviceID, key)
	if err != nil {
		return false, err
	}
	if err := commit(); err != nil {
		return false, err
	}
	return enrolled, nil
}

func TestHostKeyAuthorizeWithoutCommitDoesNotPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sftp_host_keys.json")
	store := newHostKeyStore(path)
	key := testHostKey(t)

	commit, enrolled, err := store.authorize("device-1", key)
	if err != nil {
		t.Fatal(err)
	}
	if !enrolled {
		t.Fatal("first authorize should report a provisional enrollment")
	}
	_ = commit
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("authorize without commit persisted a pin file: %v", err)
	}

	if err := commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("commit did not persist the pin: %v", err)
	}
}

func TestHostKeyStoreEnrollsThenMatches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sftp_host_keys.json")
	store := newHostKeyStore(path)
	key := testHostKey(t)

	enrolled, err := authorizeAndCommit(store, "device-1", key)
	if err != nil {
		t.Fatalf("first verify: %v", err)
	}
	if !enrolled {
		t.Fatal("first verify should enroll the key")
	}

	enrolled, err = authorizeAndCommit(store, "device-1", key)
	if err != nil {
		t.Fatalf("second verify: %v", err)
	}
	if enrolled {
		t.Fatal("second verify should match the saved pin, not enroll again")
	}

	// A fresh store reads the same file, proving trust survives a daemon
	// restart rather than only the current process.
	reopened := newHostKeyStore(path)
	enrolled, err = authorizeAndCommit(reopened, "device-1", key)
	if err != nil {
		t.Fatalf("reopened verify: %v", err)
	}
	if enrolled {
		t.Fatal("reopened verify should use the persisted pin")
	}
}

func TestHostKeyStoreRejectsMismatchAndKeepsPin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sftp_host_keys.json")
	store := newHostKeyStore(path)
	pinned := testHostKey(t)
	other := testHostKey(t)

	if _, err := authorizeAndCommit(store, "device-1", pinned); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := store.authorize("device-1", other); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("mismatch error = %v, want a clear changed-key error", err)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a failed handshake rewrote the saved pin")
	}
	state := readHostKeyState(t, path)
	if got, want := state.Devices["device-1"].PublicKey, base64.StdEncoding.EncodeToString(pinned.Marshal()); got != want {
		t.Fatalf("saved key = %q, want original %q", got, want)
	}

	// The original key still matches after the rejected attempt.
	if _, err := authorizeAndCommit(store, "device-1", pinned); err != nil {
		t.Fatalf("original key should still match: %v", err)
	}
}

func TestHostKeyStoreCorruptStateFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sftp_host_keys.json")
	store := newHostKeyStore(path)
	key := testHostKey(t)

	if err := os.WriteFile(path, []byte(`{"version":1,"devices":{"device-1":{"publicKey":"not-base64!!"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.authorize("device-1", key); err == nil {
		t.Fatal("corrupt saved key must fail closed")
	}

	if err := os.WriteFile(path, []byte(`not json`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.authorize("device-1", key); err == nil {
		t.Fatal("corrupt state file must fail closed")
	}

	if err := os.WriteFile(path, []byte(`{"version":99,"devices":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.authorize("device-1", key); err == nil {
		t.Fatal("unknown state version must fail closed")
	}
}

func TestHostKeyStoreRejectsIncompleteDevicesMap(t *testing.T) {
	for name, body := range map[string]string{
		"missing": `{"version":1}`,
		"null":    `{"version":1,"devices":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sftp_host_keys.json")
			before := []byte(body)
			if err := os.WriteFile(path, before, 0600); err != nil {
				t.Fatal(err)
			}
			store := newHostKeyStore(path)

			if _, _, err := store.authorize("device-1", testHostKey(t)); err == nil {
				t.Fatal("a state file without a devices map must fail closed")
			}
			if err := store.reset("device-1"); err == nil {
				t.Fatal("reset must not turn malformed state into a successful trust reset")
			}

			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("verification or reset rewrote the malformed state file")
			}
		})
	}
}

func TestHostKeyStoreAcceptsExplicitEmptyDevicesMap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sftp_host_keys.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"devices":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	store := newHostKeyStore(path)
	if enrolled, err := authorizeAndCommit(store, "device-1", testHostKey(t)); err != nil || !enrolled {
		t.Fatalf("verify on an explicitly empty map = enrolled %v, err %v", enrolled, err)
	}
}

func TestHostKeyStoreWriteFailureFailsClosed(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	store := newHostKeyStore(filepath.Join(blocked, "sftp_host_keys.json"))

	commit, _, err := store.authorize("device-1", testHostKey(t))
	if err == nil {
		err = commit()
	}
	if err == nil {
		t.Fatal("an unwritable pin path must fail the handshake")
	}
	if err := store.saveLocked(hostKeyState{Version: hostKeyStateVersion, Devices: map[string]hostKeyPin{}}); err == nil {
		t.Fatal("saveLocked should fail when the state directory is a file")
	}
}

func TestHostKeyStoreReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sftp_host_keys.json")
	store := newHostKeyStore(path)
	first := testHostKey(t)
	second := testHostKey(t)

	if _, err := authorizeAndCommit(store, "device-1", first); err != nil {
		t.Fatal(err)
	}
	if err := store.reset("device-1"); err != nil {
		t.Fatal(err)
	}
	enrolled, err := authorizeAndCommit(store, "device-1", second)
	if err != nil {
		t.Fatalf("verify after reset: %v", err)
	}
	if !enrolled {
		t.Fatal("reset should allow a new key to be enrolled")
	}

	// Resetting an unknown device is a no-op, not an error.
	if err := store.reset("unknown"); err != nil {
		t.Fatalf("reset unknown: %v", err)
	}
}

func TestHostKeyStoreRejectsEmptyIdentity(t *testing.T) {
	store := newHostKeyStore(filepath.Join(t.TempDir(), "sftp_host_keys.json"))
	if _, _, err := store.authorize("", testHostKey(t)); err == nil {
		t.Fatal("empty device ID must be rejected")
	}
	if _, _, err := store.authorize("device-1", nil); err == nil {
		t.Fatal("nil key must be rejected")
	}
}

func TestHostKeyStoreFilePermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "sftp_host_keys.json")
	store := newHostKeyStore(path)
	if _, err := authorizeAndCommit(store, "device-1", testHostKey(t)); err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := fileInfo.Mode().Perm(); mode&0077 != 0 {
		t.Fatalf("pin file mode = %o, want no group/other access", mode)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if mode := dirInfo.Mode().Perm(); mode&0077 != 0 {
		t.Fatalf("state dir mode = %o, want no group/other access", mode)
	}
}
