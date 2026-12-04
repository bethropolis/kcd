//go:build !darwin

package sftp

import (
	"context"
	"errors"
)

func (p *SftpPlugin) mountNativeDarwin(context.Context, string, string, SftpBody, string, bool) (string, error) {
	return "", errors.New("sftp: native WebDAV mount is only available on macOS")
}

func (p *SftpPlugin) CleanupStaleNativeMounts(context.Context) {}
func (p *SftpPlugin) stopNativeMount(string)                   {}
func nativeVolumeHost(string, string) string                   { return "" }
