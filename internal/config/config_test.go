package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/bethropolis/kcd/internal/protocol"
)

func TestDefaults(t *testing.T) {
	cfg := Defaults()
	if cfg.SFTP.Backend != "auto" {
		t.Fatalf("SFTP backend default = %q, want auto", cfg.SFTP.Backend)
	}
	if cfg.SFTP.ReadOnly != defaultSFTPReadOnly(runtime.GOOS) {
		t.Fatalf("SFTP read-only default = %v for %s", cfg.SFTP.ReadOnly, runtime.GOOS)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Network != (NetworkConfig{"5s", "10s", "15s", "60s", "30s"}) {
		t.Errorf("network defaults: %+v", cfg.Network)
	}
	if cfg.Reconnect != (ReconnectConfig{"2s", "5m", "15s", true, "1h", "24h"}) {
		t.Errorf("reconnect defaults: %+v", cfg.Reconnect)
	}
	if cfg.Discovery != (DiscoveryConfig{"30s", "60s"}) {
		t.Errorf("discovery defaults: %+v", cfg.Discovery)
	}
	if cfg.Pairing.IntentTTL != "5m" || cfg.Pairing.ListenTimeout != "60s" || cfg.Pairing.TimeoutSecs != 30 {
		t.Errorf("pairing defaults: %+v", cfg.Pairing)
	}
	if cfg.TCPPort != protocol.DefaultTCPPort {
		t.Errorf("tcp_port default = %d, want protocol.DefaultTCPPort (%d)", cfg.TCPPort, protocol.DefaultTCPPort)
	}
	if cfg.Share.PortMin != protocol.DefaultSidechannelPortMin || cfg.Share.PortMax != protocol.DefaultSidechannelPortMax {
		t.Errorf("share port range default = %d-%d, want %d-%d",
			cfg.Share.PortMin, cfg.Share.PortMax,
			protocol.DefaultSidechannelPortMin, protocol.DefaultSidechannelPortMax)
	}
	if cfg.Cache != (CacheConfig{}) || cfg.Ping.AppName != "" || cfg.Notifications.AppName() != "KDE Connect" {
		t.Fatal("default cache paths or notification inheritance changed")
	}
}

func TestSFTPBackendValidation(t *testing.T) {
	for _, backend := range []string{"auto", "native", "sshfs"} {
		t.Run(backend, func(t *testing.T) {
			cfg := Defaults()
			cfg.SFTP.Backend = backend
			if err := cfg.Validate(); err != nil {
				t.Fatalf("Validate() rejected backend %q: %v", backend, err)
			}
		})
	}
	cfg := Defaults()
	cfg.SFTP.Backend = "fuse"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "invalid sftp backend") {
		t.Fatalf("Validate() error = %v, want invalid SFTP backend", err)
	}
}

func TestSFTPReadOnlyDefaultPreservesPlatformBehavior(t *testing.T) {
	for _, tc := range []struct {
		goos string
		want bool
	}{
		{goos: "darwin", want: true},
		{goos: "linux", want: false},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			if got := defaultSFTPReadOnly(tc.goos); got != tc.want {
				t.Fatalf("defaultSFTPReadOnly(%q) = %v, want %v", tc.goos, got, tc.want)
			}
		})
	}
}

func TestValidateNotifyBackendIsOSAware(t *testing.T) {
	if err := validateNotifyBackend("darwin", "osascript"); err != nil {
		t.Fatalf("darwin osascript rejected: %v", err)
	}
	if err := validateNotifyBackend("linux", "notify-send"); err != nil {
		t.Fatalf("linux notify-send rejected: %v", err)
	}
	if err := validateNotifyBackend("linux", "osascript"); err == nil {
		t.Fatal("osascript accepted on linux")
	}
	if err := validateNotifyBackend("darwin", "notify-send"); err == nil {
		t.Fatal("notify-send accepted on darwin")
	}
	if err := validateNotifyBackend("linux", "bogus"); err == nil {
		t.Fatal("bogus backend accepted")
	}
}

func TestValidateRejectsRemovedAskPrompts(t *testing.T) {
	cfg := Defaults()
	cfg.Share.Accept = "ask"
	if err := cfg.Validate(); err == nil {
		t.Fatal("share.accept=ask accepted after prompts removal")
	}
	cfg = Defaults()
	cfg.Pairing.AcceptRequests = "ask"
	if err := cfg.Validate(); err == nil {
		t.Fatal("pairing.accept_requests=ask accepted after prompts removal")
	}
	// The new defaults validate cleanly.
	cfg = Defaults()
	if cfg.Pairing.AcceptRequests != "auto" {
		t.Fatalf("pairing accept default = %q, want auto", cfg.Pairing.AcceptRequests)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("defaults rejected: %v", err)
	}
}

func TestValidateRejectsHookPlaceholderExecutable(t *testing.T) {
	cfg := Defaults()
	cfg.Hooks = map[string]HookConfig{
		"battery.threshold": {Command: []string{"{payload.cmd}", "arg"}},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected placeholder executable to be rejected")
	}
	cfg.Hooks = map[string]HookConfig{
		"battery.threshold": {Command: []string{"notify-send", "{payload.title}"}},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate rejected placeholder in argument: %v", err)
	}
}

func TestValidateRejectsNameThatSanitizesEmpty(t *testing.T) {
	cfg := Defaults()
	cfg.DeviceName = "!!!"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected sanitized-empty device name to be rejected")
	}
}

func loadTOML(t *testing.T, text string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kcd.toml")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoadDefaults(t *testing.T) {
	for _, contents := range []string{"", "device_name = 'legacy'\n[plugins]\nping = false\n"} {
		cfg, err := loadTOML(t, contents)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Network != Defaults().Network || cfg.Pairing.IntentTTL != "5m" || cfg.ConfigPath == "" {
			t.Fatal("omitted fields did not retain defaults")
		}
	}
	path := filepath.Join(t.TempDir(), "absent.toml")
	cfg, err := Load(path)
	if err != nil || cfg.Validate() != nil {
		t.Fatalf("missing file must return valid defaults: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("Load unexpectedly created missing file")
	}
}

func TestEnsureDeviceIDPreservesConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kcd.toml")
	original := "# keep this comment\ndevice_name = 'legacy'\n"
	if err := os.WriteFile(path, []byte(original), 0400); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.EnsureDeviceID(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatalf("config changed after device ID generation: %q", data)
	}
	id, err := os.ReadFile(filepath.Join(dir, "device_id"))
	if err != nil || strings.TrimSpace(string(id)) != cfg.DeviceID {
		t.Fatalf("device_id = %q, cfg = %q, err = %v", id, cfg.DeviceID, err)
	}
	if mode := fileMode(t, filepath.Join(dir, "device_id")); mode != 0600 {
		t.Fatalf("device_id mode = %o, want 600", mode)
	}
}

func TestLoadDeviceIDPrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kcd.toml")
	if err := os.WriteFile(path, []byte("device_id = 'from-config'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "device_id"), []byte("from-file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.DeviceID != "from-config" {
		t.Fatalf("Load device ID = %q, err = %v", cfg.DeviceID, err)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "overrides adjacent") {
		t.Fatalf("warnings = %#v", cfg.Warnings)
	}
}

func TestLoadDropInsOverrideLexicallyAndMergeMaps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kcd.toml")
	if err := os.WriteFile(path, []byte("device_name = 'base'\n[commands]\nfirst = 'one'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dropins := filepath.Join(dir, "kcd.toml.d")
	if err := os.Mkdir(dropins, 0700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{
		"90-later.toml":   "device_name = 'later'\n[commands]\nsecond = 'two'\n",
		"50-earlier.toml": "device_name = 'earlier'\n[commands]\nfirst = 'updated'\n",
	} {
		if err := os.WriteFile(filepath.Join(dropins, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DeviceName != "later" || cfg.Commands["first"] != "updated" || cfg.Commands["second"] != "two" {
		t.Fatalf("drop-in merge = name %q commands %#v", cfg.DeviceName, cfg.Commands)
	}
}

func TestLoadLegacyRemovedKeysSilentAndAskMigrated(t *testing.T) {
	cfg, err := loadTOML(t, `
config_version = 1
cache_dir = "/tmp/cache"
[popups]
enabled = true
[backends]
sound_file = "x.wav"
[share]
accept = "ask"
[pairing]
accept_requests = "ask"
ask_fallback = "reject"
[devices.abc123]
alias = "Phone"
commands = { saludo = "echo hi" }
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Share.Accept != "auto" {
		t.Fatalf("share accept = %q, want migrated auto", cfg.Share.Accept)
	}
	if cfg.Pairing.AcceptRequests != "auto" {
		t.Fatalf("pairing accept_requests = %q, want migrated auto", cfg.Pairing.AcceptRequests)
	}
	askWarnings := 0
	for _, warning := range cfg.Warnings {
		if strings.Contains(warning, "unknown config key") {
			t.Fatalf("legacy removed key warned: %q", warning)
		}
		if strings.Contains(warning, "\"ask\"") {
			askWarnings++
		}
	}
	if askWarnings != 2 {
		t.Fatalf("ask migration warnings = %d, want 2 (warnings %#v)", askWarnings, cfg.Warnings)
	}
}

func TestLoadReportsUnknownKeysWithSuggestion(t *testing.T) {
	cfg, err := loadTOML(t, "notification_plugn = true\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "notification_plugin") {
		t.Fatalf("warnings = %#v", cfg.Warnings)
	}
}

func TestDurationAliasesPreserveLegacyValues(t *testing.T) {
	legacy, err := loadTOML(t, "[share]\naccept_timeout_secs = 300\n")
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Share.AcceptTimeoutSecs != 300 || legacy.Share.AcceptTimeout != FlexDuration(5*time.Minute) {
		t.Fatalf("legacy duration = %d/%v", legacy.Share.AcceptTimeoutSecs, legacy.Share.AcceptTimeout)
	}
	modern, err := loadTOML(t, "[share]\naccept_timeout_secs = 300\naccept_timeout = '45s'\n")
	if err != nil {
		t.Fatal(err)
	}
	if modern.Share.AcceptTimeoutSecs != 45 {
		t.Fatalf("modern alias did not win: %d", modern.Share.AcceptTimeoutSecs)
	}
}

func TestHookAndRunCommandConfig(t *testing.T) {
	cfg, err := loadTOML(t, "[hooks]\n\"battery.threshold\" = ['notify-send', '{payload.charge}']\n[runcommand]\ndefault_timeout = '2m'\n")
	if err != nil {
		t.Fatal(err)
	}
	hook, ok := cfg.Hooks["battery.threshold"]
	if !ok || len(hook.Command) != 2 || hook.Command[1] != "{payload.charge}" {
		t.Fatalf("hooks = %#v", cfg.Hooks)
	}
	if time.Duration(cfg.RunCommand.DefaultTimeout) != 2*time.Minute {
		t.Fatalf("runcommand timeout = %v", cfg.RunCommand.DefaultTimeout)
	}
}

func TestEnvironmentOverridesAndInstancePaths(t *testing.T) {
	t.Setenv("KCD_SHARE__ACCEPT", "never")
	t.Setenv("KCD_PLUGINS__RUNCOMMAND", "false")
	t.Setenv("KCD_INSTANCE", "test-one")
	cfg, err := Load(filepath.Join(t.TempDir(), "kcd.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Share.Accept != "never" || cfg.Plugins.RunCommand {
		t.Fatalf("environment overrides not applied: share=%q runcommand=%v", cfg.Share.Accept, cfg.Plugins.RunCommand)
	}
	if !strings.Contains(cfg.SocketPath, "kcd-test-one") || !strings.Contains(cfg.StateDir, "kcd-test-one") {
		t.Fatalf("instance suffix missing: socket=%q state=%q", cfg.SocketPath, cfg.StateDir)
	}
}

func TestPerDevicePluginOverrideOnlyRestrictsGlobalPlugin(t *testing.T) {
	cfg := Defaults()
	cfg.Devices["phone"] = DeviceConfig{Plugins: map[string]bool{"runcommand": false}}
	if cfg.PluginEnabledForDevice("phone", "RunCommand") {
		t.Fatal("per-device disabled plugin was allowed")
	}
	if !cfg.PluginEnabledForDevice("tablet", "RunCommand") {
		t.Fatal("unconfigured device lost globally enabled plugin")
	}
	cfg.Plugins.RunCommand = false
	if cfg.PluginEnabledForDevice("tablet", "RunCommand") {
		t.Fatal("per-device override re-enabled globally disabled plugin")
	}
}

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// The config_version key was removed (it never gated anything); old files
// carrying it must still load, with the key silently ignored.
func TestRemovedConfigVersionKeyStillLoads(t *testing.T) {
	if _, err := loadTOML(t, "config_version = 42\n"); err != nil {
		t.Fatalf("legacy config_version key rejected: %v", err)
	}
}

func TestLockDeviceRemoteUnlockDefaultsOffAndCanBeEnabled(t *testing.T) {
	defaultConfig, err := loadTOML(t, "device_name = 'legacy'\n")
	if err != nil {
		t.Fatal(err)
	}
	if defaultConfig.LockDevice.AllowRemoteUnlock {
		t.Fatal("remote unlock must be disabled by default")
	}
	configured, err := loadTOML(t, "device_name = 'legacy'\n[lockdevice]\nallow_remote_unlock = true\n")
	if err != nil {
		t.Fatal(err)
	}
	if !configured.LockDevice.AllowRemoteUnlock {
		t.Fatal("explicit allow_remote_unlock setting was ignored")
	}
}

func TestLoadOverridesAndRoundTrip(t *testing.T) {
	cfg, err := loadTOML(t, `
[network]
dial_timeout = "750ms"
handshake_timeout = "12s"
sidechannel_timeout = "25s"
transfer_idle_timeout = "90s"
[reconnect]
initial_backoff = "3s"
max_backoff = "6m"
flap_threshold = "20s"
sighting_driven = false
fallback_max = "2h"
stale_after = "48h"
[discovery]
broadcast_interval = "45s"
broadcast_idle_interval = "90s"
[cache]
sms_attachments_dir = "/tmp/sms"
album_art_dir = "/tmp/art"
contacts_dir = "/tmp/contacts"
[pairing]
intent_ttl = "7m"
listen_timeout = "2m"
[notifications]
app_name = "My daemon"
"*" = "show"
"com.example" = "silent"
[ping]
app_name = "KDE Connect"
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Network != (NetworkConfig{"750ms", "12s", "25s", "90s", "30s"}) || cfg.Reconnect != (ReconnectConfig{"3s", "6m", "20s", false, "2h", "48h"}) || cfg.Discovery != (DiscoveryConfig{"45s", "90s"}) {
		t.Fatal("duration overrides not decoded")
	}
	if cfg.Cache != (CacheConfig{"/tmp/sms", "/tmp/art", "/tmp/contacts"}) || cfg.Pairing.IntentTTL != "7m" || cfg.Pairing.ListenTimeout != "2m" {
		t.Fatal("cache/pairing overrides not decoded")
	}
	if cfg.Notifications.AppName() != "My daemon" || cfg.Ping.AppName != "KDE Connect" {
		t.Fatal("explicit ping override must survive, including the historical default name")
	}
	if !reflect.DeepEqual(cfg.Notifications.Filters(), NotificationConfig{"*": "show", "com.example": "silent"}) {
		t.Fatal("notification filter decode failed")
	}
	path := filepath.Join(t.TempDir(), "saved.toml")
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConfigPath = path
	if !reflect.DeepEqual(cfg, reloaded) {
		t.Fatal("config changed after save/load round trip")
	}
}

func TestDurationValidation(t *testing.T) {
	fields := []struct{ section, key string }{
		{"network", "dial_timeout"}, {"network", "handshake_timeout"}, {"network", "sidechannel_timeout"},
		{"network", "keepalive_idle"},
		{"reconnect", "initial_backoff"}, {"reconnect", "max_backoff"}, {"reconnect", "flap_threshold"},
		{"reconnect", "fallback_max"}, {"reconnect", "stale_after"},
		{"discovery", "broadcast_interval"}, {"discovery", "broadcast_idle_interval"},
		{"pairing", "intent_ttl"}, {"pairing", "listen_timeout"},
		{"mpris", "position_interval"},
	}
	for _, field := range fields {
		for _, value := range []string{"", "nonsense", "10", "0", "0s", "-1s", "9999999999999999999h"} {
			t.Run(field.section+"."+field.key+"/"+value, func(t *testing.T) {
				text := "[" + field.section + "]\n" + field.key + " = '" + value + "'\n"
				if _, err := loadTOML(t, text); err == nil || !strings.Contains(err.Error(), field.section+"."+field.key) {
					t.Fatalf("Load error = %v; want field-specific validation error", err)
				}
			})
		}
	}
}

func TestDurationRelationships(t *testing.T) {
	for _, section := range []struct{ name, initial, maximum string }{
		{"reconnect", "initial_backoff", "max_backoff"},
		{"discovery", "broadcast_interval", "broadcast_idle_interval"},
	} {
		for _, maximum := range []string{"999ms", "1s", "2s"} {
			text := "[" + section.name + "]\n" + section.initial + " = '1s'\n" + section.maximum + " = '" + maximum + "'\n"
			_, err := loadTOML(t, text)
			if maximum == "999ms" {
				if err == nil || !strings.Contains(err.Error(), section.name+"."+section.maximum) {
					t.Fatalf("expected relationship error, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("equal or larger maximum should be valid: %v", err)
			}
		}
	}
}

func TestFallbackMaxRelationship(t *testing.T) {
	// fallback_max must be >= max_backoff: the parked fallback may only
	// space attempts wider than the legacy loop, never tighter.
	if _, err := loadTOML(t, "[reconnect]\nfallback_max = '1m'\n"); err == nil ||
		!strings.Contains(err.Error(), "reconnect.fallback_max") {
		t.Fatalf("expected fallback_max relationship error, got %v", err)
	}
	if _, err := loadTOML(t, "[reconnect]\nmax_backoff = '5m'\nfallback_max = '1h'\n"); err != nil {
		t.Fatalf("wider fallback_max should be valid: %v", err)
	}
	// Pre-1.20 configs that raised max_backoff above the new 1h fallback
	// default must keep loading in legacy mode: fallback_max is unused
	// with sighting_driven=false, so the relationship is not enforced.
	if _, err := loadTOML(t, "[reconnect]\nsighting_driven = false\nmax_backoff = '2h'\n"); err != nil {
		t.Fatalf("legacy max_backoff above default fallback must stay valid: %v", err)
	}
	if _, err := loadTOML(t, "[reconnect]\nsighting_driven = true\nmax_backoff = '2h'\n"); err == nil ||
		!strings.Contains(err.Error(), "reconnect.fallback_max") {
		t.Fatalf("expected fallback_max relationship error when sighting-driven, got %v", err)
	}
}

func TestKeepAliveIdleFloor(t *testing.T) {
	// Below 10s the radio never sleeps: reject, even though the value
	// parses as a positive duration.
	if _, err := loadTOML(t, "[network]\nkeepalive_idle = '5s'\n"); err == nil ||
		!strings.Contains(err.Error(), "network.keepalive_idle") {
		t.Fatalf("expected keepalive_idle floor error, got %v", err)
	}
	if _, err := loadTOML(t, "[network]\nkeepalive_idle = '120s'\n"); err != nil {
		t.Fatalf("120s keepalive_idle should be valid: %v", err)
	}
}

func TestNotificationConfig(t *testing.T) {
	for _, cfg := range []NotificationConfig{nil, {}, {"app_name": ""}, {"*": "silent"}} {
		if cfg.AppName() != "KDE Connect" {
			t.Fatal("missing or empty app_name must use default")
		}
		filters := cfg.Filters()
		if _, ok := filters["app_name"]; ok {
			t.Fatal("reserved app_name leaked into filters")
		}
		filters["new"] = "show"
		if _, ok := cfg["new"]; ok {
			t.Fatal("Filters returned shared map")
		}
	}
	cfg := NotificationConfig{"app_name": "Custom", "*": "silent", "app": "show"}
	filters := cfg.Filters()
	filters["app"] = "silent"
	cfg["*"] = "show"
	if cfg.AppName() != "Custom" || cfg["app"] != "show" || filters["*"] != "silent" {
		t.Fatal("filter map copy or app name failed")
	}
}

func TestDuration(t *testing.T) {
	for value, want := range map[string]time.Duration{"1ns": time.Nanosecond, "750ms": 750 * time.Millisecond, "1m30s": 90 * time.Second} {
		if got := Duration(value); got != want {
			t.Errorf("Duration(%q) = %v, want %v", value, got, want)
		}
	}
	t.Run("unvalidated value", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("malformed duration should expose programming error")
			}
		}()
		Duration("not-a-duration")
	})
}

func TestLoadErrors(t *testing.T) {
	for _, text := range []string{"[", "[network]\ndial_timeout = 2", "tcp_port = 0"} {
		if _, err := loadTOML(t, text); err == nil {
			t.Fatalf("expected error loading %q", text)
		}
	}
	if _, err := Load(t.TempDir()); err == nil {
		t.Fatal("expected read error for directory")
	}
}

func TestTCPPortRange(t *testing.T) {
	for _, port := range []int{1715, 1765, -1, 0, 8080} {
		cfg := Defaults()
		cfg.TCPPort = port
		if err := cfg.Validate(); err == nil {
			t.Errorf("expected validation error for tcp_port %d", port)
		}
	}
	for _, port := range []int{1716, 1720, 1764} {
		cfg := Defaults()
		cfg.TCPPort = port
		if err := cfg.Validate(); err != nil {
			t.Errorf("unexpected validation error for valid tcp_port %d: %v", port, err)
		}
	}
}

func TestExampleConfig(t *testing.T) {
	path := filepath.Join("..", "..", "packaging", "kcd.example.toml")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Plugins, Defaults().Plugins) {
		t.Fatal("example changed plugin defaults")
	}
	var parsed Config
	metadata, err := toml.DecodeFile(path, &parsed)
	if err != nil {
		t.Fatal(err)
	}
	if unknown := metadata.Undecoded(); len(unknown) != 0 {
		t.Fatalf("unknown/misplaced example settings: %v", unknown)
	}
}

func TestValidateRejectsAcceptTypos(t *testing.T) {
	cfg := Defaults()
	cfg.Share.Accept = "nevr"
	if err := cfg.Validate(); err == nil {
		t.Fatal("share.accept typo accepted; handlers only check ==never so it would fail open")
	}
	cfg = Defaults()
	cfg.Pairing.AcceptRequests = "autoo"
	if err := cfg.Validate(); err == nil {
		t.Fatal("pairing.accept_requests typo accepted")
	}
	for _, ok := range []string{"always", "auto", "never"} {
		cfg = Defaults()
		cfg.Share.Accept = ok
		if err := cfg.Validate(); err != nil {
			t.Errorf("share.accept %q rejected: %v", ok, err)
		}
	}
	cfg = Defaults()
	cfg.Pairing.AcceptRequests = "never"
	if err := cfg.Validate(); err != nil {
		t.Errorf("pairing.accept_requests never rejected: %v", err)
	}
}
