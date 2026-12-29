//go:build darwin

package macbridge

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"structs"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// cfRunLoopSourceContext mirrors CFRunLoopSourceContext on 64-bit Darwin. The
// layout is a candidate and must be checked against the SDK before native use.
type cfRunLoopSourceContext struct {
	_               structs.HostLayout
	Version         int
	Info            unsafe.Pointer
	Retain          uintptr
	Release         uintptr
	CopyDescription uintptr
	Equal           uintptr
	Hash            uintptr
	Schedule        uintptr
	Cancel          uintptr
	Perform         uintptr
}

// runLoop owns one locked OS thread running CFRunLoop. All Objective-C work is
// posted through the bounded job queue so callbacks and object lifetime stay on
// that thread.
type runLoop struct {
	api     *runtimeAPI
	queue   *jobQueue
	perform uintptr

	preMu sync.Mutex
	pre   []func()

	startOnce  sync.Once
	startErr   error
	closeOnce  sync.Once
	threadDone chan struct{}
	ready      chan error
	doneOnce   sync.Once
	ref        atomic.Uintptr
	source     atomic.Uintptr
	lifecycle  Lifecycle
}

func newRunLoop(api *runtimeAPI) *runLoop {
	loop := &runLoop{api: api}
	loop.queue = newJobQueue(64, loop.wake)
	return loop
}

func (r *runLoop) start() error {
	r.startOnce.Do(func() {
		if err := r.lifecycle.Start(); err != nil {
			r.startErr = err
			return
		}
		r.perform = purego.NewCallback(func(unsafe.Pointer) { r.drain() })
		r.ready = make(chan error, 1)
		r.threadDone = make(chan struct{})
		go r.run()
		r.startErr = <-r.ready
		if r.startErr != nil {
			r.lifecycle.Stop()
		}
	})
	return r.startErr
}

func (r *runLoop) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	r.prepareFoundationRunLoop()

	ref := r.api.cfRunLoopGetCurrent()
	if ref == 0 {
		r.ready <- fmt.Errorf("macbridge: CFRunLoopGetCurrent returned null")
		close(r.threadDone)
		return
	}
	r.ref.Store(ref)

	context := cfRunLoopSourceContext{
		Version: 0,
		Info:    unsafe.Pointer(r.queue),
		Perform: r.perform,
	}
	source := r.api.cfRunLoopSourceCreate(0, 0, unsafe.Pointer(&context))
	runtime.KeepAlive(context)
	if source == 0 {
		r.ready <- fmt.Errorf("macbridge: CFRunLoopSourceCreate failed")
		close(r.threadDone)
		return
	}
	r.source.Store(source)
	r.api.cfRunLoopAddSource(ref, source, r.api.commonModes)

	r.ready <- nil
	for {
		r.api.cfRunLoopRun()
		if r.lifecycle.Closed() {
			break
		}
		r.preMu.Lock()
		jobs := r.pre
		r.pre = nil
		r.preMu.Unlock()
		if len(jobs) == 0 {
			break
		}
		for _, fn := range jobs {
			if r.lifecycle.Closed() {
				break
			}
			r.withAutoreleasePool(fn)
		}
	}

	r.api.cfRunLoopRemoveSource(ref, source, r.api.commonModes)
	r.api.cfRelease(source)
	close(r.threadDone)
}

// prepareFoundationRunLoop touches NSRunLoop on the locked owner thread before
// IOBluetooth objects or delegates are created there. IOBluetooth uses both
// CoreFoundation and Foundation run-loop machinery for asynchronous callbacks.
func (r *runLoop) prepareFoundationRunLoop() {
	r.withAutoreleasePool(func() {
		class, err := r.api.cache.class("NSRunLoop")
		if err != nil {
			fmt.Fprintf(os.Stderr, "macbridge: NSRunLoop initialization failed: %v\n", err)
			return
		}
		selector, err := r.api.cache.sel("currentRunLoop")
		if err != nil {
			fmt.Fprintf(os.Stderr, "macbridge: NSRunLoop selector unavailable: %v\n", err)
			return
		}
		if objc.Send[objc.ID](objc.ID(class), selector) == 0 {
			fmt.Fprintln(os.Stderr, "macbridge: NSRunLoop currentRunLoop returned nil")
		}
	})
}

func (r *runLoop) withAutoreleasePool(fn func()) {
	if r.api.autoreleasePush == nil || r.api.autoreleasePop == nil {
		fn()
		return
	}
	pool := r.api.autoreleasePush()
	defer r.api.autoreleasePop(pool)
	fn()
}

// wake signals the sticky source and wakes the loop. A signal posted before
// CFRunLoopRun starts is not lost.
func (r *runLoop) wake() error {
	if r.lifecycle.Closed() {
		return ErrBridgeClosed
	}
	source := r.source.Load()
	ref := r.ref.Load()
	if source == 0 || ref == 0 {
		return ErrBridgeClosed
	}
	r.api.cfRunLoopSourceSignal(source)
	r.api.cfRunLoopWakeUp(ref)
	return nil
}

func (r *runLoop) drain() {
	r.preMu.Lock()
	hasPre := len(r.pre) > 0
	r.preMu.Unlock()
	if hasPre {
		// Leave the run loop so the pending IOBluetooth operation can be
		// initiated outside a source callback, then restart it.
		if ref := r.ref.Load(); ref != 0 {
			r.api.cfRunLoopStop(ref)
		}
	}
	r.withAutoreleasePool(r.queue.drain)
}

func (r *runLoop) Post(fn func()) error { return r.queue.post(fn) }

func (r *runLoop) PostBeforeRun(fn func()) error {
	if r.lifecycle.Closed() {
		return ErrBridgeClosed
	}
	r.preMu.Lock()
	r.pre = append(r.pre, fn)
	r.preMu.Unlock()
	return r.wake()
}

func (r *runLoop) PostWait(ctx context.Context, fn func()) error {
	return r.queue.postWait(ctx, fn)
}

func (r *runLoop) Done() <-chan struct{} { return r.threadDone }

func (r *runLoop) stop() {
	r.lifecycle.Stop()
	if ref := r.ref.Load(); ref != 0 {
		r.api.cfRunLoopStop(ref)
		r.api.cfRunLoopWakeUp(ref)
	}
}

// Close stops the queue and run loop with a bounded join.
func (r *runLoop) Close() error {
	r.closeOnce.Do(func() {
		r.queue.close()
		r.stop()
	})
	if r.threadDone == nil {
		return nil
	}
	select {
	case <-r.threadDone:
		return nil
	case <-time.After(2 * time.Second):
		return fmt.Errorf("macbridge: run loop did not stop")
	}
}

var _ Loop = (*runLoop)(nil)

// RunMainRunLoopUntil pumps the process main run loop on the calling
// goroutine until done delivers, then returns the delivered error. The
// caller must be locked to the main OS thread (runtime.LockOSThread):
// IOBluetooth host-controller power notifications only deliver while the
// main loop is being pumped (see watcher_darwin.go hardware notes), and
// the daemon's dedicated bridge loop is not a substitute.
//
// A dummy source keeps CFRunLoopRun from returning immediately with no
// sources registered. If the main loop cannot be pumped (frameworks
// unavailable, not on the main thread), it degrades to blocking on done
// directly: the daemon still runs, only power-transition delivery is
// affected.
func RunMainRunLoopUntil(done <-chan error) error {
	api, err := loadRuntime()
	if err != nil {
		return <-done
	}
	current, main := api.cfRunLoopGetCurrent(), api.cfRunLoopGetMain()
	if current == 0 || main == 0 || current != main {
		return <-done
	}

	// Stop via a sticky source signal rather than CFRunLoopStop from the
	// helper goroutine: a fast exit (bad config, --help, startup error)
	// can finish before the main loop enters CFRunLoopRun, and a stop
	// fired into an idle loop is lost. The signal stays pending until the
	// loop runs, and the perform callback sees finished and stops it.
	var finished atomic.Bool
	perform := purego.NewCallback(func(unsafe.Pointer) {
		if finished.Load() {
			api.cfRunLoopStop(main)
		}
	})
	context := cfRunLoopSourceContext{Version: 0, Perform: perform}
	source := api.cfRunLoopSourceCreate(0, 0, unsafe.Pointer(&context))
	runtime.KeepAlive(context)
	if source == 0 {
		return <-done
	}
	api.cfRunLoopAddSource(main, source, api.commonModes)
	defer func() {
		api.cfRunLoopRemoveSource(main, source, api.commonModes)
		api.cfRelease(source)
	}()

	result := make(chan error, 1)
	go func() {
		err := <-done
		result <- err
		finished.Store(true)
		api.cfRunLoopSourceSignal(source)
		api.cfRunLoopWakeUp(main)
	}()
	for {
		api.cfRunLoopRun()
		select {
		case err := <-result:
			return err
		default:
		}
	}
}
