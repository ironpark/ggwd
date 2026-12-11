// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package ggwd

import (
	"testing"

	"github.com/ironpark/ggwd/internal/ui"
)

type eventTestWindow struct {
	ui.AppWindow
	public *Window
}

func (w eventTestWindow) Handle() any { return w.public }

func TestNativeEventsKeepWindowAndOffsets(t *testing.T) {
	a, b := new(Window), new(Window)
	wa, wb := eventTestWindow{public: a}, eventTestWindow{public: b}
	comp := eventFromUI(ui.CompositionEvent{Window: wa, Text: "한😀", Start: 3, End: 7, Seq: 11}).(CompositionEvent)
	if comp.Window != a || comp.Text != "한😀" || comp.Start != 3 || comp.End != 7 || comp.Done || comp.Replacement != nil || comp.Seq != 11 {
		t.Fatalf("composition: %+v", comp)
	}
	compRepl := eventFromUI(ui.CompositionEvent{Window: wa, Text: "매", Start: 3, End: 3, HasReplacement: true, ReplacementStart: -3, ReplacementEnd: 0, ReplacedText: "나", Seq: 12}).(CompositionEvent)
	if compRepl.Replacement == nil || *compRepl.Replacement != (TextRange{Start: -3, End: 0}) || compRepl.ReplacedText != "나" || compRepl.Seq != 12 {
		t.Fatalf("composition with replacement: %+v", compRepl)
	}
	text := eventFromUI(ui.TextEvent{Window: wb, Text: "é", HasReplacement: true, ReplacementStart: -1, ReplacementEnd: 0, ReplacedText: "e", Seq: 13}).(TextEvent)
	if text.Window != b || text.Replacement == nil || *text.Replacement != (TextRange{Start: -1, End: 0}) || text.ReplacedText != "e" || text.Seq != 13 {
		t.Fatalf("text: %+v", text)
	}
	if plain := eventFromUI(ui.TextEvent{Window: wb, Text: "a"}).(TextEvent); plain.Replacement != nil {
		t.Fatalf("text without a replacement: %+v", plain)
	}
	drag := eventFromUI(ui.DragEvent{Window: wa, Phase: int(DragMoved), X: 12.5, Y: 30}).(DragEvent)
	if drag.Window != a || drag.Phase != DragMoved || drag.X != 12.5 || drag.Y != 30 {
		t.Fatalf("drag: %+v", drag)
	}
	key := eventFromUI(ui.KeyEvent{Window: wb, Key: ui.KeyA, Pressed: true, Modifiers: ui.KeyModifiers{Meta: true}, ConsumedByIME: true, IMEInputSource: true}).(KeyEvent)
	if key.Window != b || !key.Modifiers.Meta || key.Modifiers.Ctrl || !key.ConsumedByIME || !key.IMEInputSource {
		t.Fatalf("key: %+v", key)
	}
	click := eventFromUI(ui.MouseButtonEvent{Window: wa, Pressed: true, Modifiers: ui.KeyModifiers{Shift: true}}).(MouseButtonEvent)
	if click.Window != a || !click.Pressed || !click.Modifiers.Shift {
		t.Fatalf("mouse button: %+v", click)
	}
	scroll := eventFromUI(ui.ScrollEvent{Window: wb, Y: -2, Modifiers: ui.KeyModifiers{Ctrl: true}}).(ScrollEvent)
	if scroll.Window != b || scroll.Y != -2 || !scroll.Modifiers.Ctrl {
		t.Fatalf("scroll: %+v", scroll)
	}
	state := eventFromUI(ui.WindowStateEvent{Window: wa, State: ui.WindowStateMaximized}).(WindowStateEvent)
	if state.Window != a || state.State != WindowStateMaximized {
		t.Fatalf("window state: %+v", state)
	}
}
