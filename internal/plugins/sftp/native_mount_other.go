//go:build !darwin

package sftp

import (
	"context"
	"errors"

	"github.com/bethropolis/kcd/internal/device"
)

type nativeMount struct{}

func (p *SftpPlugin) mountNativeDarwin(context.Context, device.Peer, SftpBody, string, bool) (string, error) {
	return "", errors.New("sftp: native WebDAV mount is only available on macOS")
}

func (p *SftpPlugin) CleanupStaleNativeMounts(context.Context) NativeMountCleanup {
	return NativeMountCleanup{}
}

func (p *SftpPlugin) stopNativeMount(string) {}

func (p *SftpPlugin) nativeMountCandidate(string) string { return "" }
