//go:build !linux

package mousepad

import "errors"

// initUinput is unavailable off Linux: uinput devices do not exist there.
func (p *MousepadPlugin) initUinput() error {
	return errors.New("mousepad: uinput is only available on Linux")
}

func (p *MousepadPlugin) sendYdotoolSocketMove(_, _ int32) error {
	return errors.New("mousepad: ydotool socket move is only available on Linux")
}
