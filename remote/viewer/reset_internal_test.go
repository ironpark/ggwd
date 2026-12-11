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

package viewer

import (
	"runtime"
	"testing"
	"time"

	"github.com/ironpark/ggwd"
)

func resetCounterEntries() int {
	viewerResetMu.Lock()
	defer viewerResetMu.Unlock()
	return len(viewerResetCounters)
}

// TestResetCounterClaimAndCleanup checks that a ResetCounter applies once per new value, that
// ResetWindow's clear starts a window over, and that a window's entry goes away with the window.
func TestResetCounterClaimAndCleanup(t *testing.T) {
	base := resetCounterEntries()
	w := new(ggwd.Window)
	if claimResetCounter(w, 0) {
		t.Fatal("ResetCounter 0 was claimed")
	}
	if !claimResetCounter(w, 1) || claimResetCounter(w, 1) || !claimResetCounter(w, 3) || claimResetCounter(w, 2) {
		t.Fatal("ResetCounter edges were not monotonic")
	}
	clearResetCounter(w)
	if !claimResetCounter(w, 1) {
		t.Fatal("a cleared window did not start over at ResetCounter 1")
	}
	if got := resetCounterEntries(); got != base+1 {
		t.Fatalf("entries = %d, want %d", got, base+1)
	}
	runtime.KeepAlive(w)
	w = nil

	deadline := time.Now().Add(5 * time.Second)
	for resetCounterEntries() != base {
		if time.Now().After(deadline) {
			t.Fatalf("the closed window's entry stayed: %d entries, want %d", resetCounterEntries(), base)
		}
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
}
