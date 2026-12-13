package macbridge

import "context"

// Loop is the dedicated run-loop seam. The Darwin implementation binds a
// CFRunLoop; tests and callers can use a fake without Objective-C.
type Loop interface {
	Post(func()) error
	// PostBeforeRun runs fn on the loop thread with CFRunLoop stopped, then
	// restarts the loop. IOBluetooth operations that register completion
	// sources must be initiated here; starting them inside a run-loop source
	// callback can lose the completion on macOS.
	PostBeforeRun(func()) error
	PostWait(context.Context, func()) error
	Done() <-chan struct{}
	Close() error
}
