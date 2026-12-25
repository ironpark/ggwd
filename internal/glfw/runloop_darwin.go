// Copyright 2026 The ggwd Authors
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

package glfw

import (
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/ironpark/ggwd/internal/cocoa"
)

// MainRunLoopWaiter waits in the main thread's run loop. Its source is what Wake signals: a signal
// stays until a run has taken it, so one that comes before Wait is not lost.
type MainRunLoopWaiter struct {
	loop, source, mode uintptr

	runInMode func(mode uintptr, seconds float64, returnAfterSourceHandled bool) int32
	signal    func(source uintptr)
	wakeUp    func(loop uintptr)
}

// NewMainRunLoopWaiter creates a waiter, whose Wait is for the main thread.
func NewMainRunLoopWaiter() *MainRunLoopWaiter {
	return newRunLoopWaiter("CFRunLoopGetMain")
}

// newRunLoopWaiter creates a waiter in the run loop that the CoreFoundation function get returns.
func newRunLoopWaiter(get string) *MainRunLoopWaiter {
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	w := &MainRunLoopWaiter{}
	purego.RegisterLibFunc(&w.runInMode, cf, "CFRunLoopRunInMode")
	purego.RegisterLibFunc(&w.signal, cf, "CFRunLoopSourceSignal")
	purego.RegisterLibFunc(&w.wakeUp, cf, "CFRunLoopWakeUp")
	var getLoop func() uintptr
	purego.RegisterLibFunc(&getLoop, cf, get)
	var create func(allocator uintptr, order int, context unsafe.Pointer) uintptr
	purego.RegisterLibFunc(&create, cf, "CFRunLoopSourceCreate")
	var add func(loop, source, mode uintptr)
	purego.RegisterLibFunc(&add, cf, "CFRunLoopAddSource")

	// A CFRunLoopSourceContext of version 0 with no callbacks, which is copied: to be signaled is
	// all the source is for. Its info, which nothing reads, makes it the waiter's own: a run loop
	// leaves out a source equal to one it has, and AppKit has one with nothing set.
	context := [10]uintptr{1: uintptr(unsafe.Pointer(w))}
	w.loop, w.mode = getLoop(), uintptr(nsDefaultRunLoopMode.ID)
	w.source = create(0, 0, unsafe.Pointer(&context))
	add(w.loop, w.source, w.mode)
	return w
}

// Wait runs the main run loop until it has served something. It must be called on the main thread.
func (w *MainRunLoopWaiter) Wait() {
	pool := cocoa.NSAutoreleasePool_new()
	defer pool.Release()
	w.runInMode(w.mode, 1, true)
}

// Wake makes Wait return.
func (w *MainRunLoopWaiter) Wake() {
	w.signal(w.source)
	w.wakeUp(w.loop)
}
