// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package ggwd_test

import (
	"math"
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/ironpark/ggwd"
	"github.com/ironpark/ggwd/internal/cocoa"
	"github.com/ironpark/ggwd/native"
)

type nsRange struct {
	Location uintptr
	Length   uintptr
}

func TestMacOSTextInputIndicator(t *testing.T) {
	w, err := ggwd.NewWindow(&ggwd.WindowOptions{
		Title:  "ggwd text input indicator test",
		Width:  320,
		Height: 200,
		Hidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	nsWindow := objc.ID(native.Handle(w))
	if nsWindow == 0 {
		t.Fatal("native handle is nil")
	}
	view := nsWindow.Send(objc.RegisterName("contentView"))
	if view == 0 {
		t.Fatal("contentView is nil")
	}

	selInputContext := objc.RegisterName("inputContext")
	selPlacement := objc.RegisterName("preferredTextAccessoryPlacement")
	selFirstRect := objc.RegisterName("firstRectForCharacterRange:actualRange:")
	selUnionRect := objc.RegisterName("unionRectInVisibleSelectedRange")

	const (
		placementUnspecified = 0
		placementInvisible   = 3
	)

	queryFirstRect := func() cocoa.NSRect {
		return cocoa.Send[cocoa.NSRect](view, selFirstRect, nsRange{}, uintptr(0))
	}
	queryUnionRect := func() cocoa.NSRect {
		return cocoa.SendRect(view, selUnionRect)
	}
	queryPlacement := func() int {
		return cocoa.Send[int](view, selPlacement)
	}

	// 1. Disabled text input: inputContext must be nil, placement invisible, rects zero.
	w.SetTextInputEnabled(false)
	if ctx := view.Send(selInputContext); ctx != 0 {
		t.Errorf("inputContext when disabled = %#x, want nil", ctx)
	}
	if got := queryPlacement(); got != placementInvisible {
		t.Errorf("preferredTextAccessoryPlacement when disabled = %d, want %d", got, placementInvisible)
	}
	if got := queryFirstRect(); got != (cocoa.NSRect{}) {
		t.Errorf("firstRectForCharacterRange when disabled = %+v, want zero", got)
	}
	if got := queryUnionRect(); got != (cocoa.NSRect{}) {
		t.Errorf("unionRectInVisibleSelectedRange when disabled = %+v, want zero", got)
	}

	// 2. Enabled with a visible caret inside the view bounds.
	w.SetTextInputRect(20, 30, 1, 18)
	w.SetTextInputEnabled(true)
	if ctx := view.Send(selInputContext); ctx == 0 {
		t.Error("inputContext when enabled = nil, want non-nil")
	}
	if got := queryPlacement(); got != placementUnspecified {
		t.Errorf("preferredTextAccessoryPlacement with visible caret = %d, want %d", got, placementUnspecified)
	}
	if got := queryFirstRect(); got.Size.Height != 18 || got.Size.Width != 1 {
		t.Errorf("firstRectForCharacterRange with visible caret = %+v, want 1x18", got)
	}
	if got := queryUnionRect(); got.Size.Height != 18 || got.Size.Width != 1 {
		t.Errorf("unionRectInVisibleSelectedRange with visible caret = %+v, want 1x18", got)
	}

	// 3. Enabled, but caret occluded/clipped away (empty rect): keep inputContext, hide indicator.
	w.SetTextInputRect(0, 0, 0, 0)
	if ctx := view.Send(selInputContext); ctx == 0 {
		t.Error("inputContext when occluded = nil, want non-nil so typing still reaches IME")
	}
	if got := queryPlacement(); got != placementInvisible {
		t.Errorf("preferredTextAccessoryPlacement when occluded = %d, want %d", got, placementInvisible)
	}
	if got := queryFirstRect(); got != (cocoa.NSRect{}) {
		t.Errorf("firstRectForCharacterRange when occluded = %+v, want zero", got)
	}
	if got := queryUnionRect(); got != (cocoa.NSRect{}) {
		t.Errorf("unionRectInVisibleSelectedRange when occluded = %+v, want zero", got)
	}

	// 4. Enabled, but caret outside the view bounds: hide indicator.
	w.SetTextInputRect(-50, 30, 1, 18)
	if got := queryPlacement(); got != placementInvisible {
		t.Errorf("preferredTextAccessoryPlacement when offscreen = %d, want %d", got, placementInvisible)
	}
	if got := queryFirstRect(); got != (cocoa.NSRect{}) {
		t.Errorf("firstRectForCharacterRange when offscreen = %+v, want zero", got)
	}

	// 5. Disable again after being enabled: inputContext returns to nil.
	w.SetTextInputRect(20, 30, 1, 18)
	w.SetTextInputEnabled(false)
	if ctx := view.Send(selInputContext); ctx != 0 {
		t.Errorf("inputContext after re-disabling = %#x, want nil", ctx)
	}
	if got := queryPlacement(); got != placementInvisible {
		t.Errorf("preferredTextAccessoryPlacement after re-disabling = %d, want %d", got, placementInvisible)
	}
}

func TestMacOSNSTextInputClientRangesAndReplacements(t *testing.T) {
	w, err := ggwd.NewWindow(&ggwd.WindowOptions{
		Title:  "ggwd NSTextInputClient test",
		Width:  320,
		Height: 200,
		Hidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	view := objc.ID(native.Handle(w)).Send(objc.RegisterName("contentView"))
	if view == 0 {
		t.Fatal("contentView is nil")
	}

	selSetMarked := objc.RegisterName("setMarkedText:selectedRange:replacementRange:")
	selInsertText := objc.RegisterName("insertText:replacementRange:")
	selUnmarkText := objc.RegisterName("unmarkText")
	selSelectedRange := objc.RegisterName("selectedRange")
	selMarkedRange := objc.RegisterName("markedRange")
	selAttrSub := objc.RegisterName("attributedSubstringForProposedRange:actualRange:")
	selString := objc.RegisterName("string")
	selAutorelease := objc.RegisterName("autorelease")

	nsStr := func(s string) objc.ID {
		return cocoa.NSString_alloc().InitWithUTF8String(s).ID.Send(selAutorelease)
	}
	noRange := nsRange{Location: uintptr(math.MaxInt), Length: 0}
	querySelected := func() nsRange {
		return objc.Send[nsRange](view, selSelectedRange)
	}
	queryMarked := func() nsRange {
		return objc.Send[nsRange](view, selMarkedRange)
	}
	querySub := func(loc, length uintptr) string {
		attr := objc.Send[objc.ID](view, selAttrSub, nsRange{Location: loc, Length: length}, uintptr(0))
		if attr == 0 {
			return "<nil>"
		}
		return (cocoa.NSString{ID: attr.Send(selString)}).String()
	}

	w.SetTextInputEnabled(true)
	w.SetTextInputContext("", "")

	// 1. Mark "ㅁ" with caret at end (selectedRange = {1, 0}), then commit "ㅁ".
	// After commit, selectedRange MUST be {1, 0} (end of "ㅁ"), NOT {2, 0}.
	view.Send(selSetMarked, nsStr("ㅁ"), nsRange{Location: 1, Length: 0}, noRange)
	if got := querySelected(); got != (nsRange{Location: 1, Length: 0}) {
		t.Fatalf("selectedRange while marking 'ㅁ' = %+v, want {1 0}", got)
	}
	view.Send(selInsertText, nsStr("ㅁ"), noRange)
	if got := querySelected(); got != (nsRange{Location: 1, Length: 0}) {
		t.Fatalf("selectedRange after committing 'ㅁ' = %+v, want {1 0}", got)
	}
	if got := querySub(0, 1); got != "ㅁ" {
		t.Fatalf("attributedSubstring(0,1) after committing 'ㅁ' = %q, want \"ㅁ\"", got)
	}

	// 2. Replace committed "ㅁ" (range {0, 1}) with marked "매" via setMarkedText replacementRange.
	view.Send(selSetMarked, nsStr("매"), nsRange{Location: 1, Length: 0}, nsRange{Location: 0, Length: 1})
	if got := queryMarked(); got != (nsRange{Location: 0, Length: 1}) {
		t.Fatalf("markedRange after replacing 'ㅁ' with marked '매' = %+v, want {0 1}", got)
	}
	if got := querySelected(); got != (nsRange{Location: 1, Length: 0}) {
		t.Fatalf("selectedRange after replacing 'ㅁ' with marked '매' = %+v, want {1 0}", got)
	}
	if got := querySub(0, 2); got != "매" {
		t.Fatalf("attributedSubstring(0,2) after replacing 'ㅁ' with marked '매' = %q, want \"매\"", got)
	}

	// 3. Intra-marked splice: mark "axz", then splice "b" at {1, 1} -> "abz".
	view.Send(selUnmarkText)
	w.SetTextInputContext("", "")
	view.Send(selSetMarked, nsStr("axz"), nsRange{Location: 3, Length: 0}, noRange)
	view.Send(selSetMarked, nsStr("b"), nsRange{Location: 1, Length: 0}, nsRange{Location: 1, Length: 1})
	if got := querySub(0, 3); got != "abz" {
		t.Fatalf("intra-marked splice result = %q, want \"abz\"", got)
	}
	if got := querySelected(); got != (nsRange{Location: 2, Length: 0}) {
		t.Fatalf("intra-marked splice selectedRange = %+v, want {2 0}", got)
	}

	// 4. Empty setMarkedText clears marked state and resets selectedRange.
	w.SetTextInputContext("가", "")
	view.Send(selSetMarked, nsStr("나"), nsRange{Location: 1, Length: 0}, noRange)
	view.Send(selSetMarked, nsStr(""), nsRange{Location: 0, Length: 0}, noRange)
	if got := queryMarked(); got.Location != uintptr(math.MaxInt) {
		t.Fatalf("markedRange after empty setMarkedText = %+v, want NSNotFound", got)
	}
	if got := querySelected(); got != (nsRange{Location: 1, Length: 0}) {
		t.Fatalf("selectedRange after empty setMarkedText = %+v, want {1 0}", got)
	}
}
