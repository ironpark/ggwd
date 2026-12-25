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

//go:build !ios

package ui

import (
	"github.com/ironpark/ggwd/internal/glfw"
	"github.com/ironpark/ggwd/internal/thread"
)

// serveOSBetweenCalls keeps AppKit's main run loop going while a frame is drawn and presented,
// which takes most of the time in a window that keeps drawing. The window's own events are left
// for pumpEvents, as they are queued until something asks NSApp for them; what is served is what
// other views on the thread wait for, such as WebKit's messages from the process of a page.
func serveOSBetweenCalls(t thread.Thread) {
	if t, ok := t.(*thread.OSThread); ok {
		t.SetWaiter(glfw.NewMainRunLoopWaiter())
	}
}
