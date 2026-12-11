// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package ggwd

import "github.com/ironpark/ggwd/internal/ui"

func RunOnMainThreadForTest(f func()) {
	ui.Get().RunOnMainThread(f)
}

func DrainEventsForTest() []Event {
	raw := ui.Get().DrainEvents()
	out := make([]Event, 0, len(raw))
	for _, ev := range raw {
		out = append(out, eventFromUI(ev))
	}
	return out
}
