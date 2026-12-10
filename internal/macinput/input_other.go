//go:build !darwin

package macinput

import "fmt"

func unsupported() error { return fmt.Errorf("macinput: native input is only available on macOS") }

func moveRelative(float64, float64, bool) error { return unsupported() }
func moveAbsolute(int, int, bool) error         { return unsupported() }
func setButton(Button, bool, Modifiers) error   { return unsupported() }
func scroll(float64, float64) error             { return unsupported() }
func key(uint16, bool, Modifiers) error         { return unsupported() }
func typeText(string, Modifiers) error          { return unsupported() }
