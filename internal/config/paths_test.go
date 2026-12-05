package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandUserPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cases := []struct{ name, in, want string }{
		{"empty", "", ""},
		{"absolute", "/var/lib/kcd", "/var/lib/kcd"},
		{"relative", "downloads/kcd", "downloads/kcd"},
		{"bare tilde", "~", home},
		{"tilde slash", "~/Downloads/kcd", filepath.Join(home, "Downloads", "kcd")},
		{"tilde alone", "~/", home},
		{"tilde user", "~alice/Downloads", "~alice/Downloads"},
		{"middle tilde", "/srv/~/kcd", "/srv/~/kcd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := expandUserPath(tc.in); got != tc.want {
				t.Fatalf("expandUserPath(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExpandUserPathWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	if got := expandUserPath("~/Downloads/kcd"); got != "~/Downloads/kcd" {
		t.Fatalf("expandUserPath without HOME = %q, want the original path", got)
	}
}

func TestConfigExpandPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := Defaults()
	cfg.CertFile = "~/cert.pem"
	cfg.KeyFile = "~/key.pem"
	cfg.SocketPath = "~/kcd.sock"
	cfg.StateDir = "~/state"
	cfg.CacheDir = "~/cache"
	cfg.RuntimeDir = "~/run"
	cfg.DownloadDir = "~/Downloads/kcd"
	cfg.IPC.ReadOnlySocket = "~/kcd-ro.sock"
	cfg.Cache = CacheConfig{
		SMSAttachmentsDir: "~/sms",
		AlbumArtDir:       "~/art",
		ContactsDir:       "~/contacts",
	}
	cfg.Notification.IconCacheDir = "~/icons"
	cfg.SFTP.MountDir = "~/mnt"
	cfg.Backends.SoundFile = "~/ring.oga"
	cfg.Devices = map[string]DeviceConfig{
		"abc": {DownloadDir: "~/device-downloads"},
	}

	cfg.expandPaths()

	checks := []struct {
		name string
		got  string
		want string
	}{
		{"cert_file", cfg.CertFile, filepath.Join(home, "cert.pem")},
		{"key_file", cfg.KeyFile, filepath.Join(home, "key.pem")},
		{"socket_path", cfg.SocketPath, filepath.Join(home, "kcd.sock")},
		{"state_dir", cfg.StateDir, filepath.Join(home, "state")},
		{"cache_dir", cfg.CacheDir, filepath.Join(home, "cache")},
		{"runtime_dir", cfg.RuntimeDir, filepath.Join(home, "run")},
		{"download_dir", cfg.DownloadDir, filepath.Join(home, "Downloads", "kcd")},
		{"ipc.readonly_socket", cfg.IPC.ReadOnlySocket, filepath.Join(home, "kcd-ro.sock")},
		{"cache.sms_attachments_dir", cfg.Cache.SMSAttachmentsDir, filepath.Join(home, "sms")},
		{"cache.album_art_dir", cfg.Cache.AlbumArtDir, filepath.Join(home, "art")},
		{"cache.contacts_dir", cfg.Cache.ContactsDir, filepath.Join(home, "contacts")},
		{"notification_plugin.icon_cache_dir", cfg.Notification.IconCacheDir, filepath.Join(home, "icons")},
		{"sftp.mount_dir", cfg.SFTP.MountDir, filepath.Join(home, "mnt")},
		{"backends.sound_file", cfg.Backends.SoundFile, filepath.Join(home, "ring.oga")},
		{"devices.abc.download_dir", cfg.Devices["abc"].DownloadDir, filepath.Join(home, "device-downloads")},
	}
	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s = %q, want %q", check.name, check.got, check.want)
		}
	}
}

func TestLoadExpandsHomePaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KCD_SFTP__MOUNT_DIR", "~/env-mnt")

	path := filepath.Join(home, "config", "kcd.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	contents := `
download_dir = "~/Downloads/kcd"
cert_file = "~/cert.pem"
key_file = "~/key.pem"
socket_path = "~/kcd.sock"
state_dir = "~/state"
cache_dir = "~/cache"
runtime_dir = "~/run"

[ipc]
readonly_socket = "~/kcd-ro.sock"

[sftp]
mount_dir = "~/file-mnt"

[cache]
sms_attachments_dir = "~/sms"
album_art_dir = "~/art"
contacts_dir = "~/contacts"

[notification_plugin]
icon_cache_dir = "~/icons"

[backends]
sound_file = "~/ring.oga"

[devices."abc"]
download_dir = "~/device-downloads"
`
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	checks := []struct {
		name string
		got  string
		want string
	}{
		{"config path", cfg.ConfigPath, path},
		{"download_dir", cfg.DownloadDir, filepath.Join(home, "Downloads", "kcd")},
		{"cert_file", cfg.CertFile, filepath.Join(home, "cert.pem")},
		{"key_file", cfg.KeyFile, filepath.Join(home, "key.pem")},
		{"socket_path", cfg.SocketPath, filepath.Join(home, "kcd.sock")},
		{"state_dir", cfg.StateDir, filepath.Join(home, "state")},
		{"cache_dir", cfg.CacheDir, filepath.Join(home, "cache")},
		{"runtime_dir", cfg.RuntimeDir, filepath.Join(home, "run")},
		{"ipc.readonly_socket", cfg.IPC.ReadOnlySocket, filepath.Join(home, "kcd-ro.sock")},
		{"sftp.mount_dir env override", cfg.SFTP.MountDir, filepath.Join(home, "env-mnt")},
		{"cache.sms_attachments_dir", cfg.Cache.SMSAttachmentsDir, filepath.Join(home, "sms")},
		{"cache.album_art_dir", cfg.Cache.AlbumArtDir, filepath.Join(home, "art")},
		{"cache.contacts_dir", cfg.Cache.ContactsDir, filepath.Join(home, "contacts")},
		{"notification_plugin.icon_cache_dir", cfg.Notification.IconCacheDir, filepath.Join(home, "icons")},
		{"backends.sound_file", cfg.Backends.SoundFile, filepath.Join(home, "ring.oga")},
		{"devices.abc.download_dir", cfg.Devices["abc"].DownloadDir, filepath.Join(home, "device-downloads")},
	}
	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s = %q, want %q", check.name, check.got, check.want)
		}
	}
}

func TestLoadExpandsHomeConfigPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	path := filepath.Join(home, "cfg", "kcd.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("device_name = 'home-load'\n"), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("~/cfg/kcd.toml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigPath != path {
		t.Fatalf("ConfigPath = %q, want %q", cfg.ConfigPath, path)
	}
	if cfg.DeviceName != "home-load" {
		t.Fatalf("DeviceName = %q, want the config loaded from the expanded path", cfg.DeviceName)
	}
}

func TestEnsureDeviceIDExpandsHomePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := Defaults()
	if err := cfg.EnsureDeviceID("~/kcd.toml"); err != nil {
		t.Fatal(err)
	}
	id, err := os.ReadFile(filepath.Join(home, "device_id"))
	if err != nil {
		t.Fatal(err)
	}
	if string(id) != cfg.DeviceID+"\n" {
		t.Fatalf("device_id = %q, want %q", id, cfg.DeviceID+"\n")
	}
}
