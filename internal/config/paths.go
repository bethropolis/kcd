package config

import (
	"os"
	"path/filepath"
	"strings"
)

// expandUserPath expands a leading "~" or "~/" using the current user's home
// directory. Other tilde forms are left alone: "~user" needs a passwd lookup
// and is not part of the supported config syntax.
func expandUserPath(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == "~" {
		return home
	}
	return filepath.Join(home, path[2:])
}

// expandPaths expands path-valued settings after TOML decoding and environment
// overrides, so both sources get the same treatment. Command and hook
// arguments are deliberately excluded: they are argv, not paths, and the hooks
// runner keeps them literal.
func (c *Config) expandPaths() {
	c.CertFile = expandUserPath(c.CertFile)
	c.KeyFile = expandUserPath(c.KeyFile)
	c.SocketPath = expandUserPath(c.SocketPath)
	c.StateDir = expandUserPath(c.StateDir)
	c.CacheDir = expandUserPath(c.CacheDir)
	c.RuntimeDir = expandUserPath(c.RuntimeDir)
	c.DownloadDir = expandUserPath(c.DownloadDir)
	c.IPC.ReadOnlySocket = expandUserPath(c.IPC.ReadOnlySocket)
	c.Cache.SMSAttachmentsDir = expandUserPath(c.Cache.SMSAttachmentsDir)
	c.Cache.AlbumArtDir = expandUserPath(c.Cache.AlbumArtDir)
	c.Cache.ContactsDir = expandUserPath(c.Cache.ContactsDir)
	c.Notification.IconCacheDir = expandUserPath(c.Notification.IconCacheDir)
	c.SFTP.MountDir = expandUserPath(c.SFTP.MountDir)
	c.Backends.SoundFile = expandUserPath(c.Backends.SoundFile)
	for id, dev := range c.Devices {
		dev.DownloadDir = expandUserPath(dev.DownloadDir)
		c.Devices[id] = dev
	}
}
