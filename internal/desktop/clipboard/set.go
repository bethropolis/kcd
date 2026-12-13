// Package clipboard provides shared desktop clipboard operations.
package clipboard

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/bethropolis/kcd/internal/sysexec"
)

// SetText copies text to the active clipboard using the platform clipboard tool.
func SetText(ctx context.Context, text string, exec *sysexec.Exec) error {
	return setTextForOS(ctx, text, exec, runtime.GOOS)
}

func setTextForOS(ctx context.Context, text string, exec *sysexec.Exec, goos string) error {
	if exec == nil {
		exec = sysexec.New(nil)
	}
	if goos == "darwin" {
		tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if _, err := exec.RunInputEnv(tctx, text, "pbcopy", []string{"LC_CTYPE=UTF-8"}); err != nil {
			return fmt.Errorf("clipboard: set text: %w", err)
		}
		return nil
	}
	name := "xclip"
	args := []string{"-selection", "clipboard", "-i"}
	// WAYLAND_SOCKET (socket-activated sessions) names the socket directly
	// when WAYLAND_DISPLAY is unset; either means Wayland is in play.
	if os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("WAYLAND_SOCKET") != "" {
		if _, err := exec.LookPath("wl-copy"); err == nil {
			name, args = "wl-copy", nil
		}
	}
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("clipboard: find %s: %w", name, err)
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := exec.RunInput(tctx, text, name, args...); err != nil {
		return fmt.Errorf("clipboard: set text: %w", err)
	}
	return nil
}
