package mousepad

import (
	"context"
	"strconv"
	"strings"

	"github.com/bethropolis/kcd/internal/log"
)

func (p *MousepadPlugin) handleCliclickMove(body MousepadBody) {
	if body.Scroll {
		p.logger.Debug("mousepad: cliclick backend does not support scrolling")
		return
	}
	p.cliclickMu.Lock()
	defer p.cliclickMu.Unlock()

	command := "m:"
	if p.cliclickLeftHeld {
		command = "dm:"
	}
	command += cliclickDelta(body.Dx) + "," + cliclickDelta(body.Dy)
	p.runCliclickLocked(command)
}

func (p *MousepadPlugin) handleCliclickEvent(body MousepadBody) {
	p.cliclickMu.Lock()
	defer p.cliclickMu.Unlock()

	var commands []string
	if body.SingleClick {
		commands = append(commands, "c:.")
	}
	if body.DoubleClick {
		commands = append(commands, "dc:.")
	}
	if body.RightClick {
		commands = append(commands, "rc:.")
	}
	if body.SingleHold {
		commands = append(commands, "dd:.")
	}
	if body.SingleRel {
		commands = append(commands, "du:.")
	}
	if body.MiddleClick || body.Scroll {
		p.logger.Debug("mousepad: cliclick backend does not support this mouse action",
			log.Bool("middle_click", body.MiddleClick),
			log.Bool("scroll", body.Scroll),
		)
	}

	modifiers := cliclickModifiers(body)
	if len(modifiers) > 0 {
		commands = append(commands, "kd:"+strings.Join(modifiers, ","))
	}
	if body.SpecialKey != 0 {
		if key := cliclickSpecialKey(body.SpecialKey); key != "" {
			commands = append(commands, "kp:"+key)
		}
	} else if body.Key != "" {
		commands = append(commands, "t:"+body.Key)
	}
	if len(modifiers) > 0 {
		commands = append(commands, "ku:"+strings.Join(reverseStrings(modifiers), ","))
	}
	if len(commands) == 0 {
		return
	}

	if p.runCliclickLocked(commands...) {
		if body.SingleHold {
			p.cliclickLeftHeld = true
		}
		if body.SingleRel {
			p.cliclickLeftHeld = false
		}
	}
}

func (p *MousepadPlugin) runCliclickLocked(commands ...string) bool {
	return p.runCliclickWithContext(p.ctx, commands...)
}

func (p *MousepadPlugin) runCliclickWithContext(parent context.Context, commands ...string) bool {
	ctx, cancel := context.WithTimeout(parent, inputCommandTimeout)
	defer cancel()
	if _, err := p.exec.Run(ctx, "cliclick", commands...); err != nil {
		p.logger.Warn("mousepad: input command failed", log.String("cmd", "cliclick"), log.Error(err))
		return false
	}
	return true
}

func (p *MousepadPlugin) releaseCliclickButton() {
	p.cliclickMu.Lock()
	defer p.cliclickMu.Unlock()
	if p.cliclickLeftHeld && p.runCliclickWithContext(context.Background(), "du:.") {
		p.cliclickLeftHeld = false
	}
}

func cliclickDelta(delta float64) string {
	value := strconv.FormatInt(int64(delta), 10)
	if delta >= 0 {
		return "+" + value
	}
	return value
}

func cliclickModifiers(body MousepadBody) []string {
	var modifiers []string
	if body.Ctrl {
		modifiers = append(modifiers, "ctrl")
	}
	if body.Alt {
		modifiers = append(modifiers, "alt")
	}
	if body.Shift {
		modifiers = append(modifiers, "shift")
	}
	if body.Super {
		modifiers = append(modifiers, "cmd")
	}
	return modifiers
}

func reverseStrings(values []string) []string {
	reversed := make([]string, len(values))
	for i := range values {
		reversed[len(values)-1-i] = values[i]
	}
	return reversed
}

func cliclickSpecialKey(key int) string {
	keys := map[int]string{
		1: "delete", 2: "tab", 3: "return", 4: "arrow-left",
		5: "arrow-up", 6: "arrow-right", 7: "arrow-down",
		8: "page-up", 9: "page-down", 10: "home", 11: "end",
		12: "return", 13: "fwd-delete", 14: "esc",
		21: "f1", 22: "f2", 23: "f3", 24: "f4", 25: "f5",
		26: "f6", 27: "f7", 28: "f8", 29: "f9", 30: "f10",
		31: "f11", 32: "f12",
	}
	return keys[key]
}
