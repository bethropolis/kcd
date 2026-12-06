package mousepad

import (
	"testing"

	"github.com/bendahl/uinput"
)

type fakeMouse struct {
	uinput.Mouse
	closed bool
}

func (m *fakeMouse) Close() error {
	m.closed = true
	return nil
}

type fakeKeyboard struct {
	uinput.Keyboard
	closed bool
}

func (k *fakeKeyboard) Close() error {
	k.closed = true
	return nil
}

func TestCloseReleasesUinputDevices(t *testing.T) {
	p := &MousepadPlugin{}
	mouse := &fakeMouse{}
	keyboard := &fakeKeyboard{}
	p.mouse = mouse
	p.keyboard = keyboard

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if !mouse.closed || !keyboard.closed {
		t.Fatal("uinput devices were not closed")
	}
	if p.mouse != nil || p.keyboard != nil {
		t.Fatal("uinput handles not cleared")
	}
}
