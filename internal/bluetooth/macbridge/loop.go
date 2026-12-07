package macbridge

import "context"

// Loop is the dedicated run-loop seam. The Darwin implementation binds a
// CFRunLoop; tests and callers can use a fake without Objective-C.
type Loop interface {
	Post(func()) error
	PostWait(context.Context, func()) error
	Done() <-chan struct{}
	Close() error
}
