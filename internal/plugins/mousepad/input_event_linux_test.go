//go:build linux

package mousepad

import (
	"syscall"
	"testing"
	"unsafe"
)

func TestLinuxInputEventMatchesKernelLayout(t *testing.T) {
	// struct input_event is timeval + type/code/value. On 32-bit Linux the
	// timeval is 8 bytes; on 64-bit it is 16. Hardcoding int64 made the
	// armv7 write 8 bytes too long.
	want := unsafe.Sizeof(syscall.Timeval{}) + 8
	if got := unsafe.Sizeof(linuxInputEvent{}); got != want {
		t.Fatalf("linuxInputEvent size = %d, want %d", got, want)
	}
}
