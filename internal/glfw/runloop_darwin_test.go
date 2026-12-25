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
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// AppKit can have a source with nothing set in the run loop before the waiter comes, and a run loop
// leaves out a source equal to one it has.
func TestRunLoopWaiterWakesBesideEmptySource(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatal(err)
	}
	var current func() uintptr
	purego.RegisterLibFunc(&current, cf, "CFRunLoopGetCurrent")
	var create func(allocator uintptr, order int, context unsafe.Pointer) uintptr
	purego.RegisterLibFunc(&create, cf, "CFRunLoopSourceCreate")
	var add func(loop, source, mode uintptr)
	purego.RegisterLibFunc(&add, cf, "CFRunLoopAddSource")
	var empty [10]uintptr
	add(current(), create(0, 0, unsafe.Pointer(&empty)), uintptr(nsDefaultRunLoopMode.ID))

	w := newRunLoopWaiter("CFRunLoopGetCurrent")
	for range 3 {
		start := time.Now()
		w.Wake()
		w.Wait()
		if d := time.Since(start); d > 500*time.Millisecond {
			t.Fatalf("Wait returned %v after Wake", d)
		}
	}
}
