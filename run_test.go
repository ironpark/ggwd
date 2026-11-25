// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package ggwd

import "testing"

// TestRunTouchEventsOption checks that WindowsOptions.TouchEvents reaches the ui options, and
// that touch events are off by default.
func TestRunTouchEventsOption(t *testing.T) {
	if toUIRunOptions(&RunOptions{}).TouchEvents {
		t.Error("TouchEvents of zero options = true, want false")
	}
	if !toUIRunOptions(&RunOptions{Windows: WindowsOptions{TouchEvents: true}}).TouchEvents {
		t.Error("TouchEvents = false with WindowsOptions.TouchEvents set, want true")
	}
}
