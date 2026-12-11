//go:build !linux

package digitizer

import "errors"

// defaultTabletCreator is unavailable off Linux: uinput tablets do not
// exist there (and the plugin is not registered on macOS either).
func defaultTabletCreator(_, _ int32) (TabletDevice, error) {
	return nil, errors.New("digitizer: uinput tablets are only supported on Linux")
}
