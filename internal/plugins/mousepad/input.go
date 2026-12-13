package mousepad

import (
	"context"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/macinput"
	"io"
	"strconv"
	"strings"
	"time"
)

func (p *MousepadPlugin) handleMove(body MousepadBody) {
	if body.Dx == 0 && body.Dy == 0 {
		return
	}
	if p.useNative {
		var err error
		if body.Scroll {
			err = macinput.Scroll(body.Dx, body.Dy)
		} else {
			err = macinput.MoveRelative(body.Dx, body.Dy, p.nativeLeftHeld.Load())
		}
		p.logNativeInputError(err)
		return
	}
	if body.Scroll {
		if p.useUinput {
			if body.Dy > 0 {
				p.mouse.Wheel(false, -1)
			} else if body.Dy < 0 {
				p.mouse.Wheel(false, 1)
			}
		} else if p.useYdotool {
			if body.Dy > 0 {
				p.execYdotool("mousescroll", "--", "0", "1")
			} else if body.Dy < 0 {
				p.execYdotool("mousescroll", "--", "0", "-1")
			}
		} else {
			if body.Dy > 0 {
				p.execXdotool("click", "5")
			} else if body.Dy < 0 {
				p.execXdotool("click", "4")
			}
		}
	} else {
		if p.useUinput {
			p.mouse.Move(int32(body.Dx), int32(body.Dy))
		} else if p.useYdotool {
			p.handleYdotoolMove(body.Dx, body.Dy)
		} else {
			dx := strconv.FormatFloat(body.Dx, 'f', 0, 64)
			dy := strconv.FormatFloat(body.Dy, 'f', 0, 64)
			p.execXdotool("mousemove_relative", "--", dx, dy)
		}
	}
}

func (p *MousepadPlugin) handleEvent(body MousepadBody) {
	if p.useNative {
		p.handleNativeEvent(body)
		return
	}
	if body.SingleClick {
		if p.useUinput {
			p.mouse.LeftClick()
		} else if p.useYdotool {
			p.execYdotool("click", "0xC0")
		} else {
			p.execXdotool("click", "1")
		}
	}
	if body.DoubleClick {
		if p.useUinput {
			p.mouse.LeftClick()
			p.mouse.LeftClick()
		} else if p.useYdotool {
			p.execYdotool("click", "0xC0", "0xC0")
		} else {
			p.execXdotool("click", "--repeat", "2", "1")
		}
	}
	if body.RightClick {
		if p.useUinput {
			p.mouse.RightClick()
		} else if p.useYdotool {
			p.execYdotool("click", "0xC1")
		} else {
			p.execXdotool("click", "3")
		}
	}
	if body.MiddleClick {
		if p.useUinput {
			p.mouse.MiddleClick()
		} else if p.useYdotool {
			p.execYdotool("click", "0xC2")
		} else {
			p.execXdotool("click", "2")
		}
	}
	if body.SingleHold {
		p.leftHeld.Store(true)
		if p.useUinput {
			p.mouse.LeftPress()
		} else if p.useYdotool {
			p.execYdotool("click", "0x40")
		} else {
			p.execXdotool("mousedown", "1")
		}
	}
	if body.SingleRel {
		p.leftHeld.Store(false)
		if p.useUinput {
			p.mouse.LeftRelease()
		} else if p.useYdotool {
			p.execYdotool("click", "0x80")
		} else {
			p.execXdotool("mouseup", "1")
		}
	}

	if p.useUinput {
		if body.Ctrl {
			p.keyboard.KeyDown(keyLeftctrl)
		}
		if body.Alt {
			p.keyboard.KeyDown(keyLeftalt)
		}
		if body.Shift {
			p.keyboard.KeyDown(keyLeftshift)
		}
		if body.Super {
			p.keyboard.KeyDown(keyLeftmeta)
		}
	}

	if body.SpecialKey != 0 {
		if p.useUinput {
			ukey := mapUinputKey(body.SpecialKey)
			if ukey != -1 {
				p.keyboard.KeyPress(ukey)
			} else {
				keyName := mapSpecialKey(body.SpecialKey)
				if keyName != "" {
					p.execKeyFallback(keyName, body)
				}
			}
		} else {
			keyName := mapSpecialKey(body.SpecialKey)
			if keyName != "" {
				p.execKeyFallback(keyName, body)
			}
		}
	} else if body.Key != "" {
		// Unicode can't go through uinput: use the display-server tool, with
		// "--" so leading '-' in phone text isn't misparsed as a flag.
		if p.isWayland {
			args := modifierArgs(body)
			args = append(args, body.Key)
			args = append(args, modifierReleaseArgs(body)...)
			p.runCmd("wtype", args...)
		} else {
			if key := modifiedKey(body, body.Key); key != "" {
				p.execXdotool("key", key)
			} else {
				p.execXdotool("type", "--", body.Key)
			}
		}
	}

	if p.useUinput {
		if body.Super {
			p.keyboard.KeyUp(keyLeftmeta)
		}
		if body.Shift {
			p.keyboard.KeyUp(keyLeftshift)
		}
		if body.Alt {
			p.keyboard.KeyUp(keyLeftalt)
		}
		if body.Ctrl {
			p.keyboard.KeyUp(keyLeftctrl)
		}
	}
}

// releaseHeldButtons releases a left button left held by a peer that
// disconnected (or a daemon shutting down) without SingleRel, on whichever
// backend pressed it. Without this the host button stays down indefinitely
// and later local clicks become drags.
func (p *MousepadPlugin) releaseHeldButtons() {
	if p.useNative {
		if p.nativeLeftHeld.Load() {
			if p.logNativeInputError(macinput.SetButton(macinput.ButtonLeft, false, 0)) {
				p.nativeLeftHeld.Store(false)
			}
		}
		return
	}
	if !p.leftHeld.Swap(false) {
		return
	}
	if p.useUinput {
		if p.mouse != nil {
			p.mouse.LeftRelease()
		}
	} else if p.useYdotool {
		p.execYdotool("click", "0x80")
	} else {
		p.execXdotool("mouseup", "1")
	}
}

func (p *MousepadPlugin) execKeyFallback(keyName string, body MousepadBody) {
	if p.isWayland {
		args := modifierArgs(body)
		args = append(args, "-k", keyName)
		args = append(args, modifierReleaseArgs(body)...)
		p.runCmd("wtype", args...)
	} else {
		key := keyName
		if mk := modifiedKey(body, keyName); mk != "" {
			key = mk
		}
		p.execXdotool("key", key)
	}
}

func modifierArgs(body MousepadBody) []string {
	var args []string
	for _, modifier := range modifierNames(body) {
		args = append(args, "-M", modifier)
	}
	return args
}

func modifierReleaseArgs(body MousepadBody) []string {
	mods := modifierNames(body)
	args := make([]string, 0, len(mods)*2)
	for i := len(mods) - 1; i >= 0; i-- {
		args = append(args, "-m", mods[i])
	}
	return args
}

func modifierNames(body MousepadBody) []string {
	var mods []string
	if body.Ctrl {
		mods = append(mods, "ctrl")
	}
	if body.Alt {
		mods = append(mods, "alt")
	}
	if body.Shift {
		mods = append(mods, "shift")
	}
	if body.Super {
		mods = append(mods, "super")
	}
	return mods
}

func modifiedKey(body MousepadBody, key string) string {
	mods := modifierNames(body)
	if len(mods) == 0 {
		return ""
	}
	for _, modifier := range mods {
		key = modifier + "+" + key
	}
	return key
}

func (p *MousepadPlugin) execXdotool(args ...string) {
	if err := p.sendXdotoolStream(args...); err == nil {
		return
	}
	p.runCmd("xdotool", args...)
}

func (p *MousepadPlugin) sendXdotoolStream(args ...string) error {
	p.xdotoolMu.Lock()
	defer p.xdotoolMu.Unlock()

	if p.xdotoolIn == nil {
		stream, err := p.exec.StartStream(p.ctx, "xdotool", "-")
		if err != nil {
			return err
		}
		p.xdotoolIn = stream
	}

	line := strings.Join(args, " ") + "\n"
	if _, err := io.WriteString(p.xdotoolIn, line); err != nil {
		_ = p.xdotoolIn.Close()
		p.xdotoolIn = nil
		return err
	}
	return nil
}

func (p *MousepadPlugin) execYdotool(args ...string) {
	p.runCmd("ydotool", args...)
}

func (p *MousepadPlugin) handleYdotoolMove(dx, dy float64) {
	if err := p.sendYdotoolSocketMove(int32(dx), int32(dy)); err == nil {
		return
	}
	dxStr := strconv.FormatFloat(dx, 'f', 0, 64)
	dyStr := strconv.FormatFloat(dy, 'f', 0, 64)
	p.runCmd("ydotool", "mousemove", "-x", dxStr, "-y", dyStr)
}

func (p *MousepadPlugin) runCmd(name string, arg ...string) {
	ctx, cancel := context.WithTimeout(p.ctx, inputCommandTimeout)
	defer cancel()
	if _, err := p.exec.Run(ctx, name, arg...); err != nil {
		p.logger.Warn("mousepad: input command failed", log.String("cmd", name), log.Error(err))
	}
}

// inputCommandTimeout bounds a stuck display-server tool without interrupting a normal input action.
const inputCommandTimeout = 2 * time.Second
