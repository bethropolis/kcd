package config

import (
	"strings"
	"testing"
)

func TestBluetoothDefaultsAndValidation(t *testing.T) {
	cfg := Defaults()
	want := BluetoothConfig{Enabled: false, PublishIncoming: false, SettleDelay: "500ms", ConnectTimeout: "15s", Prefer: "lan", LANFallbackAfter: "20s"}
	if cfg.Bluetooth != want {
		t.Fatalf("bluetooth defaults = %+v, want %+v", cfg.Bluetooth, want)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}

	cfg.Bluetooth.Enabled = true
	cfg.Bluetooth.Adapter = "hci0"
	cfg.Bluetooth.SettleDelay = "750ms"
	cfg.Bluetooth.ConnectTimeout = "20s"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid bluetooth config rejected: %v", err)
	}

	for _, tc := range []struct {
		name  string
		apply func(*Config)
		want  string
	}{
		{"zero settle", func(c *Config) { c.Bluetooth.SettleDelay = "0s" }, "bluetooth.settle_delay"},
		{"bad settle", func(c *Config) { c.Bluetooth.SettleDelay = "soon" }, "bluetooth.settle_delay"},
		{"negative connect", func(c *Config) { c.Bluetooth.ConnectTimeout = "-1s" }, "bluetooth.connect_timeout"},
		{"zero fallback", func(c *Config) { c.Bluetooth.LANFallbackAfter = "0s" }, "bluetooth.lan_fallback_after"},
		{"bad fallback", func(c *Config) { c.Bluetooth.LANFallbackAfter = "soon" }, "bluetooth.lan_fallback_after"},
		{"unknown prefer", func(c *Config) { c.Bluetooth.Prefer = "wifi" }, "bluetooth.prefer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Defaults()
			tc.apply(cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() error = %v, want containing %q", err, tc.want)
			}
		})
	}
}
