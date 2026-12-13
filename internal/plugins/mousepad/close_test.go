package mousepad

import (
	"testing"
)

type fakeMouse struct {
	closed bool
}

func (m *fakeMouse) Move(_, _ int32) error       { return nil }
func (m *fakeMouse) LeftClick() error            { return nil }
func (m *fakeMouse) RightClick() error           { return nil }
func (m *fakeMouse) MiddleClick() error          { return nil }
func (m *fakeMouse) LeftPress() error            { return nil }
func (m *fakeMouse) LeftRelease() error          { return nil }
func (m *fakeMouse) Wheel(_ bool, _ int32) error { return nil }
func (m *fakeMouse) Close() error                { m.closed = true; return nil }

type fakeKeyboard struct {
	closed bool
}

func (k *fakeKeyboard) KeyPress(int) error { return nil }
func (k *fakeKeyboard) KeyDown(int) error  { return nil }
func (k *fakeKeyboard) KeyUp(int) error    { return nil }
func (k *fakeKeyboard) Close() error       { k.closed = true; return nil }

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
