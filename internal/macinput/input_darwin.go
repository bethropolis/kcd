package macinput

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"
)

type point struct {
	x float64
	y float64
}

type quartzAPI struct {
	createMouseEvent    func(uintptr, uint32, point, uint32) uintptr
	createKeyboardEvent func(uintptr, uint16, bool) uintptr
	// CGEventCreateScrollWheelEvent2 takes the wheel count as size_t.
	createScrollEvent func(uintptr, uint32, uintptr, int32, int32, int32) uintptr
	createEvent       func(uintptr) uintptr
	eventLocation     func(uintptr) point
	keyboardUnicode   func(uintptr, uint64, unsafe.Pointer)
	eventFlags        func(uintptr, uint64)
	postEvent         func(uint32, uintptr)
	release           func(uintptr)
}

var (
	apiOnce sync.Once
	api     quartzAPI
	apiErr  error
)

// loadAPI binds the system framework symbols without linking the shipped binary through cgo.
func loadAPI() error {
	apiOnce.Do(func() {
		// purego.RegisterFunc panics on ABI-incompatible signatures; a
		// panic here would land in a plugin worker goroutine with no
		// recovery. Convert it to the stored error instead.
		defer func() {
			if recovered := recover(); recovered != nil {
				apiErr = fmt.Errorf("macinput: bind CoreGraphics symbols: %v", recovered)
			}
		}()
		graphics, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			apiErr = fmt.Errorf("macinput: load CoreGraphics: %w", err)
			return
		}
		coreFoundation, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			apiErr = fmt.Errorf("macinput: load CoreFoundation: %w", err)
			return
		}
		bindings := []struct {
			library uintptr
			name    string
			fn      any
		}{
			{graphics, "CGEventCreateMouseEvent", &api.createMouseEvent},
			{graphics, "CGEventCreateKeyboardEvent", &api.createKeyboardEvent},
			{graphics, "CGEventCreateScrollWheelEvent2", &api.createScrollEvent},
			{graphics, "CGEventCreate", &api.createEvent},
			{graphics, "CGEventGetLocation", &api.eventLocation},
			{graphics, "CGEventKeyboardSetUnicodeString", &api.keyboardUnicode},
			{graphics, "CGEventSetFlags", &api.eventFlags},
			{graphics, "CGEventPost", &api.postEvent},
			{coreFoundation, "CFRelease", &api.release},
		}
		for _, binding := range bindings {
			symbol, err := purego.Dlsym(binding.library, binding.name)
			if err != nil {
				apiErr = fmt.Errorf("macinput: find %s: %w", binding.name, err)
				return
			}
			if symbol == 0 {
				apiErr = fmt.Errorf("macinput: find %s: symbol not found", binding.name)
				return
			}
			purego.RegisterFunc(binding.fn, symbol)
		}
	})
	return apiErr
}

func moveRelative(dx, dy float64, dragging bool) error {
	if err := loadAPI(); err != nil {
		return err
	}
	current := api.createEvent(0)
	if current == 0 {
		return fmt.Errorf("macinput: create cursor event")
	}
	location := api.eventLocation(current)
	api.release(current)
	location.x += dx
	location.y += dy
	return postMouseMove(location, dragging)
}

func moveAbsolute(x, y int, dragging bool) error {
	if err := loadAPI(); err != nil {
		return err
	}
	return postMouseMove(point{x: float64(x), y: float64(y)}, dragging)
}

func postMouseMove(location point, dragging bool) error {
	eventType := uint32(5) // kCGEventMouseMoved
	if dragging {
		eventType = 6 // kCGEventLeftMouseDragged
	}
	event := api.createMouseEvent(0, eventType, location, uint32(ButtonLeft))
	if event == 0 {
		return fmt.Errorf("macinput: create mouse movement event")
	}
	defer api.release(event)
	api.postEvent(0, event) // kCGHIDEventTap
	return nil
}

func setButton(button Button, down bool, modifiers Modifiers) error {
	if err := loadAPI(); err != nil {
		return err
	}
	if button > ButtonMiddle {
		return fmt.Errorf("macinput: invalid mouse button %d", button)
	}
	current := api.createEvent(0)
	if current == 0 {
		return fmt.Errorf("macinput: create cursor event")
	}
	location := api.eventLocation(current)
	api.release(current)
	eventType := mouseButtonEvent(button, down)
	event := api.createMouseEvent(0, eventType, location, uint32(button))
	if event == 0 {
		return fmt.Errorf("macinput: create mouse button event")
	}
	defer api.release(event)
	api.eventFlags(event, uint64(modifiers))
	api.postEvent(0, event)
	return nil
}

func mouseButtonEvent(button Button, down bool) uint32 {
	switch button {
	case ButtonRight:
		if down {
			return 3 // kCGEventRightMouseDown
		}
		return 4 // kCGEventRightMouseUp
	case ButtonMiddle:
		if down {
			return 25 // kCGEventOtherMouseDown
		}
		return 26 // kCGEventOtherMouseUp
	default:
		if down {
			return 1 // kCGEventLeftMouseDown
		}
		return 2 // kCGEventLeftMouseUp
	}
}

func scroll(dx, dy float64) error {
	if err := loadAPI(); err != nil {
		return err
	}
	vertical := scrollStep(-dy)
	horizontal := scrollStep(dx)
	if vertical == 0 && horizontal == 0 {
		return nil
	}
	// CGEventCreateScrollWheelEvent2 avoids the C variadic ABI; line units,
	// vertical and horizontal axes.
	event := api.createScrollEvent(0, 1, 2, vertical, horizontal, 0)
	if event == 0 {
		return fmt.Errorf("macinput: create scroll event")
	}
	defer api.release(event)
	api.postEvent(0, event)
	return nil
}

func scrollStep(value float64) int32 {
	if math.IsNaN(value) || value == 0 {
		return 0
	}
	if value > 0 {
		return 1
	}
	return -1
}

func key(code uint16, down bool, modifiers Modifiers) error {
	if err := loadAPI(); err != nil {
		return err
	}
	event := api.createKeyboardEvent(0, code, down)
	if event == 0 {
		return fmt.Errorf("macinput: create keyboard event")
	}
	defer api.release(event)
	api.eventFlags(event, uint64(modifiers))
	api.postEvent(0, event)
	return nil
}

func typeText(text string, modifiers Modifiers) error {
	for _, r := range text {
		units := utf16.Encode([]rune{r})
		if len(units) == 0 {
			continue
		}
		for _, down := range []bool{true, false} {
			if err := loadAPI(); err != nil {
				return err
			}
			event := api.createKeyboardEvent(0, 0, down)
			if event == 0 {
				return fmt.Errorf("macinput: create text event")
			}
			api.eventFlags(event, uint64(modifiers))
			// CGEventKeyboardSetUnicodeString takes UniCharCount (unsigned
			// long) and a pointer; keep the Go buffer alive through the call.
			api.keyboardUnicode(event, uint64(len(units)), unsafe.Pointer(&units[0]))
			runtime.KeepAlive(units)
			api.postEvent(0, event)
			api.release(event)
		}
	}
	return nil
}
