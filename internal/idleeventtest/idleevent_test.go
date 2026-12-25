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

//go:build darwin

// Package idleeventtest checks that an app with nothing to draw gets an event at once when AppKit
// reports it outside of an NSEvent, as it does a change of screens. It is a package of its own
// because it runs ggwd.Run, once a process.
package idleeventtest

import (
	"errors"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/ironpark/ggwd"
	"github.com/ironpark/ggwd/renderer"
)

func init() {
	// ggwd.Run runs on the main thread.
	runtime.LockOSThread()
}

const (
	// trials is how often each case runs: something else can wake the loop in one of them.
	trials = 4
	// settle is how long the loop is left to come to rest before a trial.
	settle = 150 * time.Millisecond
	// late is when the loop is woken for an event that did not wake it, which takes milliseconds.
	late = 2 * time.Second
)

var (
	result  error
	waiting []time.Duration
	drawing []time.Duration
)

func TestMain(m *testing.M) {
	result = run()
	os.Exit(m.Run())
}

// changeScreens has the main thread's run loop tell the app's delegate that the screens changed,
// with no NSEvent.
func changeScreens() {
	app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
	app.Send(objc.RegisterName("delegate")).Send(
		objc.RegisterName("performSelectorOnMainThread:withObject:waitUntilDone:"),
		objc.RegisterName("applicationDidChangeScreenParameters:"), objc.ID(0), false)
}

// run changes the screens while the loop waits for an event, and then while it draws a frame after
// which nothing asks for another. The window is hidden, so that no input wakes the loop; its frames
// run all the same.
func run() error {
	var w *ggwd.Window
	var wake atomic.Pointer[time.Timer]
	var sent atomic.Int64 // when the screens were changed, in Unix nanoseconds, or 0
	change := func() {
		wake.Store(time.AfterFunc(late, ggwd.Wake))
		sent.Store(time.Now().UnixNano())
		changeScreens()
	}
	// next begins the next trial once the loop is at rest.
	next := func() {
		if len(waiting) < trials {
			time.AfterFunc(settle, change)
		} else {
			time.AfterFunc(settle, w.RequestFrame)
		}
	}
	deadline := time.Now().Add(4 * trials * late)
	time.AfterFunc(time.Until(deadline), ggwd.Wake)
	started := false
	return ggwd.Run(ggwd.HandlerFunc(func(ev ggwd.Event) error {
		if time.Now().After(deadline) {
			return errors.New("the trials did not end")
		}
		switch ev.(type) {
		case ggwd.StartEvent:
			var err error
			w, err = ggwd.NewWindow(&ggwd.WindowOptions{Title: "ggwd idle events", Width: 160, Height: 120, Hidden: true})
			return err
		case ggwd.FrameEvent:
			if !started {
				started = true
				next()
			} else if len(waiting) == trials && sent.Load() == 0 {
				change()
				// The main thread serves its run loop while the frame is drawn.
				time.Sleep(30 * time.Millisecond)
			}
		case ggwd.MonitorEvent:
			at := sent.Swap(0)
			if at == 0 {
				return nil
			}
			took := time.Since(time.Unix(0, at))
			wake.Load().Stop() // or it would wake a later trial
			if len(waiting) < trials {
				waiting = append(waiting, took)
			} else {
				drawing = append(drawing, took)
			}
			if len(drawing) == trials {
				return ggwd.Termination
			}
			next()
		}
		return nil
	}), &ggwd.RunOptions{Renderer: renderer.None})
}

func TestEventsReachAnIdleApp(t *testing.T) {
	if result != nil && !errors.Is(result, ggwd.Termination) {
		t.Fatal(result)
	}
	for name, took := range map[string][]time.Duration{"waiting": waiting, "drawing": drawing} {
		if len(took) != trials {
			t.Errorf("while %s: %d MonitorEvents, want %d", name, len(took), trials)
		}
		for _, d := range took {
			if d >= late {
				t.Errorf("while %s: a MonitorEvent did not wake the loop: they took %v", name, took)
				break
			}
		}
		t.Logf("while %s: %v", name, took)
	}
}
