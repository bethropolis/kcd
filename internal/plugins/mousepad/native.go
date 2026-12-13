package mousepad

import (
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/macinput"
)

func (p *MousepadPlugin) handleNativeEvent(body MousepadBody) {
	modifiers := nativeModifiers(body)
	if body.SingleClick {
		p.clickNative(macinput.ButtonLeft, 1, modifiers)
	}
	if body.DoubleClick {
		p.clickNative(macinput.ButtonLeft, 2, modifiers)
	}
	if body.RightClick {
		p.clickNative(macinput.ButtonRight, 1, modifiers)
	}
	if body.MiddleClick {
		p.clickNative(macinput.ButtonMiddle, 1, modifiers)
	}
	if body.SingleHold {
		if p.logNativeInputError(macinput.SetButton(macinput.ButtonLeft, true, modifiers)) {
			p.nativeLeftHeld.Store(true)
		}
	}
	if body.SingleRel {
		if p.logNativeInputError(macinput.SetButton(macinput.ButtonLeft, false, modifiers)) {
			p.nativeLeftHeld.Store(false)
		}
	}

	if body.SpecialKey != 0 {
		if key, ok := nativeSpecialKey(body.SpecialKey); ok {
			p.logNativeInputError(macinput.Key(key, true, modifiers))
			p.logNativeInputError(macinput.Key(key, false, modifiers))
		}
	} else if body.Key != "" {
		p.logNativeInputError(macinput.TypeText(body.Key, modifiers))
	}
}

func (p *MousepadPlugin) clickNative(button macinput.Button, count int, modifiers macinput.Modifiers) {
	for range count {
		p.logNativeInputError(macinput.SetButton(button, true, modifiers))
		p.logNativeInputError(macinput.SetButton(button, false, modifiers))
	}
}

// logNativeInputError reports the first native input failure and reports
// whether the operation succeeded, for callers that track held-button state.
func (p *MousepadPlugin) logNativeInputError(err error) bool {
	if err != nil {
		p.nativeFailLog.Do(func() {
			p.logger.Warn("mousepad: native input failed", log.Error(err))
		})
		return false
	}
	return true
}

func nativeModifiers(body MousepadBody) macinput.Modifiers {
	var modifiers macinput.Modifiers
	if body.Ctrl {
		modifiers |= macinput.ModifierControl
	}
	if body.Alt {
		modifiers |= macinput.ModifierAlt
	}
	if body.Shift {
		modifiers |= macinput.ModifierShift
	}
	if body.Super {
		modifiers |= macinput.ModifierCommand
	}
	return modifiers
}

func nativeSpecialKey(key int) (uint16, bool) {
	keys := map[int]uint16{
		1: 0x33, 2: 0x30, 3: 0x24, 4: 0x7B,
		5: 0x7E, 6: 0x7C, 7: 0x7D, 8: 0x74,
		9: 0x79, 10: 0x73, 11: 0x77, 12: 0x24,
		13: 0x75, 14: 0x35, 21: 0x7A, 22: 0x78,
		23: 0x63, 24: 0x76, 25: 0x60, 26: 0x61,
		27: 0x62, 28: 0x64, 29: 0x65, 30: 0x6D,
		31: 0x67, 32: 0x6F,
	}
	code, ok := keys[key]
	return code, ok
}
