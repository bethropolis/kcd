package mousepad

func mapUinputKey(k int) int {
	switch k {
	case 1:
		return keyBackspace
	case 2:
		return keyTab
	case 3, 12:
		return keyEnter
	case 4:
		return keyLeft
	case 5:
		return keyUp
	case 6:
		return keyRight
	case 7:
		return keyDown
	case 8:
		return keyPageup
	case 9:
		return keyPagedown
	case 10:
		return keyHome
	case 11:
		return keyEnd
	case 13:
		return keyDelete
	case 14:
		return keyEsc
	case 15:
		return keySysrq
	case 16:
		return keyScrolllock
	case 17:
		return keyLeftctrl
	case 18:
		return keyLeftalt
	case 19:
		return keyLeftshift
	case 20:
		return keyLeftmeta
	case 21:
		return keyF1
	case 22:
		return keyF2
	case 23:
		return keyF3
	case 24:
		return keyF4
	case 25:
		return keyF5
	case 26:
		return keyF6
	case 27:
		return keyF7
	case 28:
		return keyF8
	case 29:
		return keyF9
	case 30:
		return keyF10
	case 31:
		return keyF11
	case 32:
		return keyF12
	default:
		return -1
	}
}

func mapSpecialKey(k int) string {
	switch k {
	case 1:
		return "BackSpace"
	case 2:
		return "Tab"
	case 3, 12:
		return "Return"
	case 4:
		return "Left"
	case 5:
		return "Up"
	case 6:
		return "Right"
	case 7:
		return "Down"
	case 8:
		return "Prior"
	case 9:
		return "Next"
	case 10:
		return "Home"
	case 11:
		return "End"
	case 13:
		return "Delete"
	case 14:
		return "Escape"
	case 15:
		return "Sys_Req"
	case 16:
		return "Scroll_Lock"
	case 17:
		return "Control_L"
	case 18:
		return "Alt_L"
	case 19:
		return "Shift_L"
	case 20:
		return "Super_L"
	case 21:
		return "F1"
	case 22:
		return "F2"
	case 23:
		return "F3"
	case 24:
		return "F4"
	case 25:
		return "F5"
	case 26:
		return "F6"
	case 27:
		return "F7"
	case 28:
		return "F8"
	case 29:
		return "F9"
	case 30:
		return "F10"
	case 31:
		return "F11"
	case 32:
		return "F12"
	default:
		return ""
	}
}
