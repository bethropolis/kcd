//go:build !darwin

package mpris

func newNativeMediaBackend() nativeMediaBackend { return nil }
