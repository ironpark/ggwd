// Copyright 2018 The Ebiten Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package thread

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
)

// ErrThreadStopped is returned by Call and CallAsync when the thread has already stopped.
var ErrThreadStopped = errors.New("thread: thread is stopped")

type Thread interface {
	Loop(ctx context.Context) error
	LoopAndStop(ctx context.Context) error
	Call(f func()) error
	CallAsync(f func()) error

	private()
}

type queueItem struct {
	f func()

	// done receives a value when the execution of f is completed. done is nil for an asynchronous
	// call.
	//
	// done must be dedicated to one queue item. With NestedLoop, multiple synchronous calls can
	// be in flight at the same time, and a completion signal on a shared channel could be
	// received by a wrong caller. Each comes from doneChans, and goes back once received from.
	done chan struct{}
}

// OSThread represents an OS thread.
type OSThread struct {
	funcs chan queueItem

	// stopped is closed at stop.
	stopped  chan struct{}
	stopOnce sync.Once

	// goroutine is the ID of the goroutine running Loop, or 0 when none runs it.
	goroutine atomic.Uint64

	// waiter is what the thread waits in for its next call, if anything.
	waiter atomic.Pointer[Waiter]

	// offered counts the calls on their way to funcs, which none has received yet.
	offered atomic.Int64
}

// Waiter is a wait the OS is served in, for a thread that others beside the caller need: on macOS,
// a web view gets its input and puts up its frames on the main thread, and would stand still for as
// long as the thread waits to be called.
type Waiter interface {
	// Wait serves the OS until Wake, or for a while. It is called on the thread.
	Wait()

	// Wake ends the Wait that runs, or else the next one. It is called from any goroutine.
	Wake()
}

// NewOSThread creates a new thread.
func NewOSThread() *OSThread {
	return &OSThread{
		funcs:   make(chan queueItem),
		stopped: make(chan struct{}),
	}
}

// Loop starts the thread loop until ctx is canceled.
//
// Loop returns ctx's error if exists.
//
// Loop can be called again after it returns. Use LoopAndStop for a loop that is the
// thread's whole life.
//
// Loop must be called on the OS thread.
func (t *OSThread) Loop(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	t.goroutine.Store(goroutineID())
	defer t.goroutine.Store(0)
	return t.loop(ctx, false)
}

// IsCurrent reports whether it is called on the thread, from the goroutine running Loop: a Call
// there would block forever.
func (t *OSThread) IsCurrent() bool {
	g := t.goroutine.Load()
	return g != 0 && g == goroutineID()
}

// goroutineID returns the ID of the calling goroutine, which its stack trace starts with:
// "goroutine 1 [running]:".
func goroutineID() uint64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i >= 0 {
		b = b[:i]
	}
	id, _ := strconv.ParseUint(string(b), 10, 64)
	return id
}

// LoopAndStop runs Loop and then stops the thread.
//
// After LoopAndStop returns, Call and CallAsync do nothing.
//
// LoopAndStop returns ctx's error if exists.
//
// LoopAndStop must be called on the OS thread.
func (t *OSThread) LoopAndStop(ctx context.Context) error {
	defer t.stop()
	return t.Loop(ctx)
}

// NestedLoop runs functions requested by Call and CallAsync until ctx is canceled.
//
// NestedLoop is useful when a function invoked by Loop blocks the thread and requests
// from other goroutines must be processed in the meantime.
//
// NestedLoop returns ctx's error if exists.
//
// NestedLoop must be called on the OS thread running Loop, from within a function invoked by Loop.
func (t *OSThread) NestedLoop(ctx context.Context) error {
	return t.loop(ctx, true)
}

// SetWaiter makes Loop wait in w between calls. NestedLoop does not: it runs in the middle of
// something that already serves the OS.
func (t *OSThread) SetWaiter(w Waiter) {
	t.waiter.Store(&w)
}

// wake ends the thread's wait in its Waiter, if it has one.
func (t *OSThread) wake() {
	if w := t.waiter.Load(); w != nil {
		(*w).Wake()
	}
}

func (t *OSThread) loop(ctx context.Context, nested bool) error {
	if !nested {
		defer context.AfterFunc(ctx, t.wake)()
	}
	for {
		// A call counts itself before it wakes the thread, so it is seen here or ends the wait.
		if w := t.waiter.Load(); w != nil && !nested && t.offered.Load() == 0 && ctx.Err() == nil {
			(*w).Wait()
			continue
		}
		select {
		case item := <-t.funcs:
			t.offered.Add(-1)
			t.runItem(item)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (t *OSThread) runItem(item queueItem) {
	if item.done != nil {
		defer sendDone(item.done)
	}
	item.f()
}

func sendDone(ch chan struct{}) {
	ch <- struct{}{}
}

// stop stops serving Call and CallAsync.
//
// stop can be called multiple times.
func (t *OSThread) stop() {
	t.stopOnce.Do(func() {
		close(t.stopped)
	})
}

// Call calls f on the thread.
//
// Call returns ErrThreadStopped without executing f after LoopAndStop returns.
//
// Do not call Call from the same thread. Call would block forever.
//
// Call blocks if Loop is not called.
func (t *OSThread) Call(f func()) error {
	done := doneChans.Get().(chan struct{})
	t.offered.Add(1)
	t.wake()
	select {
	case t.funcs <- queueItem{f: f, done: done}:
	case <-t.stopped:
		t.offered.Add(-1)
		doneChans.Put(done)
		logDiscardedCall()
		return ErrThreadStopped
	}
	// Safety invariant: once handed off to the worker, wait unconditionally for <-done
	// (never race against <-t.stopped) so done is drained and idle before returning to the pool.
	<-done
	doneChans.Put(done)
	return nil
}

// doneChans are the channels Call waits on, one a call, buffered so that the thread's signal
// never waits for the caller: a channel made at each call is an allocation each, and the window
// system's thread is called several times a frame.
// A channel is returned to the pool only when guaranteed empty: either immediately on a
// rejected handoff (before the worker ever sees it) or after <-done drains the worker's signal.
var doneChans = sync.Pool{New: func() any { return make(chan struct{}, 1) }}

func (t *OSThread) private() {
}

// CallAsync tries to queue f.
// CallAsync returns immediately if f can be queued.
// CallAsync blocks if f cannot be queued.
//
// CallAsync returns ErrThreadStopped without executing f after LoopAndStop returns.
//
// Do not call CallAsync from the same thread. CallAsync would block forever.
func (t *OSThread) CallAsync(f func()) error {
	t.offered.Add(1)
	t.wake()
	select {
	case t.funcs <- queueItem{f: f}:
		return nil
	case <-t.stopped:
		t.offered.Add(-1)
		logDiscardedCall()
		return ErrThreadStopped
	}
}

// NoopThread is used to disable threading.
type NoopThread struct {
	stopped atomic.Bool
}

// NewNoopThread creates a new thread that does no threading.
func NewNoopThread() *NoopThread {
	return &NoopThread{}
}

// Loop does nothing.
func (t *NoopThread) Loop(ctx context.Context) error {
	return nil
}

// LoopAndStop stops the thread without looping.
//
// After LoopAndStop returns, Call and CallAsync do nothing.
func (t *NoopThread) LoopAndStop(ctx context.Context) error {
	t.stop()
	return nil
}

// stop stops serving Call and CallAsync.
//
// stop can be called multiple times.
func (t *NoopThread) stop() {
	t.stopped.Store(true)
}

// Call executes the func immediately.
//
// Call returns ErrThreadStopped without executing f after LoopAndStop returns.
func (t *NoopThread) Call(f func()) error {
	if t.stopped.Load() {
		logDiscardedCall()
		return ErrThreadStopped
	}
	f()
	return nil
}

// CallAsync executes the func immediately.
//
// CallAsync returns ErrThreadStopped without executing f after LoopAndStop returns.
func (t *NoopThread) CallAsync(f func()) error {
	if t.stopped.Load() {
		logDiscardedCall()
		return ErrThreadStopped
	}
	f()
	return nil
}

func (t *NoopThread) private() {
}

// logDiscardedCall records a call that was not executed as the thread was stopped.
func logDiscardedCall() {
	if !slog.Default().Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	var caller string
	// Skip logDiscardedCall and the Call or CallAsync that discarded the call.
	if _, file, line, ok := runtime.Caller(2); ok {
		caller = fmt.Sprintf("%s:%d", file, line)
	}
	slog.Debug("thread: a call was discarded as the thread was stopped", "caller", caller)
}
