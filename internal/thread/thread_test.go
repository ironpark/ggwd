// Copyright 2026 The Ebiten Authors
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

package thread_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ironpark/ggwd/internal/thread"
)

func TestNestedLoop(t *testing.T) {
	th := thread.NewOSThread()

	ctx := t.Context()
	go func() {
		_ = th.Loop(ctx)
	}()

	var values []int
	if err := th.Call(func() {
		values = append(values, 1)

		// While this function blocks the thread, another goroutine's Call must be
		// processed by NestedLoop.
		nestedCtx, nestedCancel := context.WithCancel(context.Background())
		go func() {
			defer nestedCancel()
			_ = th.Call(func() {
				values = append(values, 2)
			})
		}()
		_ = th.NestedLoop(nestedCtx)

		values = append(values, 3)
	}); err != nil {
		t.Fatalf("Call(outer) returned unexpected error: %v", err)
	}
	if err := th.Call(func() {
		values = append(values, 4)
	}); err != nil {
		t.Fatalf("Call(4) returned unexpected error: %v", err)
	}

	if got, want := values, []int{1, 2, 3, 4}; !slices.Equal(got, want) {
		t.Errorf("got: %v, want: %v", got, want)
	}
}

func TestIsCurrent(t *testing.T) {
	th := thread.NewOSThread()
	if th.IsCurrent() {
		t.Error("IsCurrent before Loop: got true, want false")
	}

	go func() {
		_ = th.Loop(t.Context())
	}()

	var current bool
	if err := th.Call(func() {
		current = th.IsCurrent()
	}); err != nil {
		t.Fatalf("Call returned unexpected error: %v", err)
	}
	if !current {
		t.Error("IsCurrent on the thread: got false, want true")
	}
	if th.IsCurrent() {
		t.Error("IsCurrent on another goroutine: got true, want false")
	}
}

func TestCallAfterLoopAndStop(t *testing.T) {
	th := thread.NewOSThread()

	ctx, cancel := context.WithCancel(context.Background())
	loopEnded := make(chan struct{})
	go func() {
		defer close(loopEnded)
		_ = th.LoopAndStop(ctx)
	}()

	// Make sure that the loop is running.
	if err := th.Call(func() {}); err != nil {
		t.Fatalf("Call while running returned unexpected error: %v", err)
	}

	cancel()
	<-loopEnded

	var called bool
	var callErr, asyncErr error
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		callErr = th.Call(func() {
			called = true
		})
		asyncErr = th.CallAsync(func() {
			called = true
		})
	}()

	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("Call after LoopAndStop must return")
	}

	if called {
		t.Error("the function must not be called after LoopAndStop")
	}
	if !errors.Is(callErr, thread.ErrThreadStopped) {
		t.Errorf("Call after LoopAndStop err = %v, want ErrThreadStopped", callErr)
	}
	if !errors.Is(asyncErr, thread.ErrThreadStopped) {
		t.Errorf("CallAsync after LoopAndStop err = %v, want ErrThreadStopped", asyncErr)
	}
}

func TestLoopAndStopUnblocksCall(t *testing.T) {
	th := thread.NewOSThread()

	// No loop is running, so this Call blocks until the thread stops.
	var callErr error
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		callErr = th.Call(func() {})
	}()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = th.LoopAndStop(ctx)

	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("LoopAndStop must unblock a blocking Call")
	}
	// The Call races with the canceled loop: the loop either ran the function before it saw the
	// cancellation, or stopped first.
	if callErr != nil && !errors.Is(callErr, thread.ErrThreadStopped) {
		t.Errorf("unblocked Call err = %v, want nil or ErrThreadStopped", callErr)
	}
}

func TestNoopThreadCallAndStop(t *testing.T) {
	th := thread.NewNoopThread()
	var ran int
	if err := th.Call(func() { ran++ }); err != nil {
		t.Fatalf("NoopThread.Call before stop = %v, want nil", err)
	}
	if err := th.CallAsync(func() { ran++ }); err != nil {
		t.Fatalf("NoopThread.CallAsync before stop = %v, want nil", err)
	}
	if ran != 2 {
		t.Fatalf("ran = %d, want 2", ran)
	}

	_ = th.LoopAndStop(context.Background())

	if err := th.Call(func() { ran++ }); !errors.Is(err, thread.ErrThreadStopped) {
		t.Fatalf("NoopThread.Call after stop = %v, want ErrThreadStopped", err)
	}
	if err := th.CallAsync(func() { ran++ }); !errors.Is(err, thread.ErrThreadStopped) {
		t.Fatalf("NoopThread.CallAsync after stop = %v, want ErrThreadStopped", err)
	}
	if ran != 2 {
		t.Fatalf("ran after stop = %d, want 2", ran)
	}
}

func TestOSThreadCallConcurrentPoolAndStop(t *testing.T) {
	for range 8 {
		th := thread.NewOSThread()
		ctx, cancel := context.WithCancel(context.Background())
		loopDone := make(chan struct{})
		go func() {
			defer close(loopDone)
			_ = th.LoopAndStop(ctx)
		}()

		const workers = 16
		const callsPerWorker = 200
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := range workers {
			go func(id int) {
				defer wg.Done()
				for i := range callsPerWorker {
					if id == 0 && i == callsPerWorker/2 {
						cancel()
					}
					var executed atomic.Int32
					err := th.Call(func() {
						executed.Add(1)
					})
					if err == nil {
						if got := executed.Load(); got != 1 {
							t.Errorf("Call returned nil but executed = %d, want 1", got)
						}
					} else if errors.Is(err, thread.ErrThreadStopped) {
						if got := executed.Load(); got != 0 {
							t.Errorf("Call returned ErrThreadStopped but executed = %d, want 0", got)
						}
					} else {
						t.Errorf("Call returned unexpected error: %v", err)
					}
				}
			}(w)
		}

		wg.Wait()
		cancel()
		<-loopDone

		// Ensure subsequent calls reliably return ErrThreadStopped and reuse pooled channels cleanly.
		for range 32 {
			var ran bool
			err := th.Call(func() { ran = true })
			if !errors.Is(err, thread.ErrThreadStopped) || ran {
				t.Fatalf("post-stop Call: err=%v ran=%v, want ErrThreadStopped and false", err, ran)
			}
		}
	}
}

func TestOSThreadCallZeroAllocs(t *testing.T) {
	th := thread.NewOSThread()
	ctx, cancel := context.WithCancel(context.Background())
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		_ = th.LoopAndStop(ctx)
	}()
	defer func() {
		cancel()
		<-loopDone
	}()

	noop := func() {}
	// Warm up pool.
	if err := th.Call(noop); err != nil {
		t.Fatalf("warmup Call: %v", err)
	}
	allocs := testing.AllocsPerRun(200, func() {
		if err := th.Call(noop); err != nil {
			t.Fatalf("Call: %v", err)
		}
	})
	if allocs != 0 {
		t.Errorf("OSThread.Call allocs = %v, want 0", allocs)
	}
}

// osWait is a wait like a run loop's: a wake is kept until a wait takes it.
type osWait struct {
	woken  chan struct{}
	served chan struct{} // what the OS has for the thread
	count  atomic.Int32
}

func (w *osWait) Wait() {
	select {
	case <-w.woken:
	case <-w.served:
		w.count.Add(1)
	}
}

func (w *osWait) Wake() {
	select {
	case w.woken <- struct{}{}:
	default:
	}
}

func TestWaiterServesBetweenCalls(t *testing.T) {
	th := thread.NewOSThread()
	w := &osWait{woken: make(chan struct{}, 1), served: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = th.LoopAndStop(ctx)
	}()
	if err := th.Call(func() { th.SetWaiter(w) }); err != nil {
		t.Fatal(err)
	}

	// With no call to run, the thread serves the OS.
	for range 3 {
		select {
		case w.served <- struct{}{}:
		case <-time.After(5 * time.Second):
			t.Fatal("the thread served nothing while no call was there")
		}
	}

	// Calls from many goroutines all run, and each ends the wait.
	var ran atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 500 {
				if i%2 == 0 {
					_ = th.Call(func() { ran.Add(1) })
				} else {
					_ = th.CallAsync(func() { ran.Add(1) })
				}
			}
		})
	}
	wg.Wait()
	if err := th.Call(func() {}); err != nil {
		t.Fatal(err)
	}
	if got := ran.Load(); got != 4000 {
		t.Errorf("calls run = %d, want 4000", got)
	}

	// A nested loop leaves the OS to what it is nested in.
	served := w.count.Load()
	if err := th.Call(func() {
		nested, end := context.WithTimeout(ctx, 20*time.Millisecond)
		defer end()
		_ = th.NestedLoop(nested)
	}); err != nil {
		t.Fatal(err)
	}
	if got := w.count.Load(); got != served {
		t.Errorf("a nested loop waited in the waiter")
	}

	// The end of the loop ends the wait, and calls after it return.
	cancel()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not end")
	}
	if err := th.Call(func() {}); !errors.Is(err, thread.ErrThreadStopped) {
		t.Errorf("Call after the end = %v, want ErrThreadStopped", err)
	}
}
