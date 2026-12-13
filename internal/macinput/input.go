// Package macinput posts native macOS mouse and keyboard events.
package macinput

// Button identifies a macOS mouse button.
type Button uint32

const (
	// ButtonLeft identifies the primary mouse button.
	ButtonLeft Button = 0
	// ButtonRight identifies the secondary mouse button.
	ButtonRight Button = 1
	// ButtonMiddle identifies the center mouse button.
	ButtonMiddle Button = 2
)

// Modifiers contains keyboard modifier flags for a synthetic event.
type Modifiers uint64

const (
	// ModifierShift marks the Shift key as held.
	ModifierShift Modifiers = 1 << 17
	// ModifierControl marks the Control key as held.
	ModifierControl Modifiers = 1 << 18
	// ModifierAlt marks the Option key as held.
	ModifierAlt Modifiers = 1 << 19
	// ModifierCommand marks the Command key as held.
	ModifierCommand Modifiers = 1 << 20
)

// MoveRelative moves the cursor by a delta and preserves a held left button when dragging.
func MoveRelative(dx, dy float64, dragging bool) error { return moveRelative(dx, dy, dragging) }

// MoveAbsolute moves the cursor to a global desktop coordinate.
func MoveAbsolute(x, y int, dragging bool) error { return moveAbsolute(x, y, dragging) }

// SetButton presses or releases a mouse button at the current cursor position.
func SetButton(button Button, down bool, modifiers Modifiers) error {
	return setButton(button, down, modifiers)
}

// Scroll posts one wheel step in each nonzero axis.
func Scroll(dx, dy float64) error { return scroll(dx, dy) }

// Key posts a keyboard key transition with modifier flags.
func Key(code uint16, down bool, modifiers Modifiers) error { return key(code, down, modifiers) }

// TypeText posts Unicode text with modifier flags.
func TypeText(text string, modifiers Modifiers) error { return typeText(text, modifiers) }
