// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package ggwd_test

import (
	"math"
	"sync"
	"testing"

	"github.com/ebitengine/purego"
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

var (
	objcRuntimeOnce sync.Once
	objcGetClass    func(objc.ID) objc.Class
	objcSetClass    func(objc.ID, objc.Class) objc.Class
	sendNewKeyEvent func(objc.ID, objc.SEL, uintptr, cocoa.NSPoint, uintptr, float64, int, objc.ID, objc.ID, objc.ID, bool, uint16) objc.ID
	sendNewMouseEv  func(objc.ID, objc.SEL, uintptr, cocoa.NSPoint, uintptr, float64, int, objc.ID, int, int, float32) objc.ID

	mockIMEHandlerMu sync.Mutex
	mockIMEHandlers  = map[objc.ID]func(ev objc.ID) bool{}
	mockViewCtxs     = map[objc.ID]objc.ID{}
	mockCtxDiscards  = map[objc.ID]int{}
	mockCtxInvalid   = map[objc.ID]int{}
)

func initObjcRuntimeHelpers() {
	objcRuntimeOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			panic(err)
		}
		symGet, err := purego.Dlsym(lib, "object_getClass")
		if err != nil {
			panic(err)
		}
		symSet, err := purego.Dlsym(lib, "object_setClass")
		if err != nil {
			panic(err)
		}
		symMsgSend, err := purego.Dlsym(lib, "objc_msgSend")
		if err != nil {
			panic(err)
		}
		purego.RegisterFunc(&objcGetClass, symGet)
		purego.RegisterFunc(&objcSetClass, symSet)
		purego.RegisterFunc(&sendNewKeyEvent, symMsgSend)
		purego.RegisterFunc(&sendNewMouseEv, symMsgSend)
	})
}

var mockInputContextClass = sync.OnceValue(func() objc.Class {
	c, err := objc.RegisterClass("GGWDTestInputContext", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
		{
			Cmd: objc.RegisterName("handleEvent:"),
			Fn: func(self objc.ID, _ objc.SEL, ev objc.ID) bool {
				mockIMEHandlerMu.Lock()
				fn := mockIMEHandlers[self]
				mockIMEHandlerMu.Unlock()
				if fn != nil {
					return fn(ev)
				}
				return false
			},
		},
		{
			Cmd: objc.RegisterName("discardMarkedText"),
			Fn: func(self objc.ID, _ objc.SEL) {
				mockIMEHandlerMu.Lock()
				mockCtxDiscards[self]++
				mockIMEHandlerMu.Unlock()
			},
		},
		{
			Cmd: objc.RegisterName("invalidateCharacterCoordinates"),
			Fn: func(self objc.ID, _ objc.SEL) {
				mockIMEHandlerMu.Lock()
				mockCtxInvalid[self]++
				mockIMEHandlerMu.Unlock()
			},
		},
		{Cmd: objc.RegisterName("activate"), Fn: func(objc.ID, objc.SEL) {}},
		{Cmd: objc.RegisterName("deactivate"), Fn: func(objc.ID, objc.SEL) {}},
	})
	if err != nil {
		panic(err)
	}
	return c
})

var mockViewClass = sync.OnceValue(func() objc.Class {
	base := objc.GetClass("GLFWContentView")
	if base == 0 {
		panic("GLFWContentView class not registered")
	}
	c, err := objc.RegisterClass("GGWDTestIMEView", base, nil, nil, []objc.MethodDef{
		{
			Cmd: objc.RegisterName("inputContext"),
			Fn: func(self objc.ID, _ objc.SEL) objc.ID {
				mockIMEHandlerMu.Lock()
				ctx := mockViewCtxs[self]
				mockIMEHandlerMu.Unlock()
				if ctx != 0 {
					return ctx
				}
				return self.SendSuper(objc.RegisterName("inputContext"))
			},
		},
	})
	if err != nil {
		panic(err)
	}
	return c
})

func newTestKeyEvent(nsWindow objc.ID, chars string, keyCode uint16, flags uintptr) objc.ID {
	initObjcRuntimeHelpers()
	selAutorelease := objc.RegisterName("autorelease")
	nsStr := func(s string) objc.ID {
		return cocoa.NSString_alloc().InitWithUTF8String(s).ID.Send(selAutorelease)
	}
	selKeyEv := objc.RegisterName("keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:")
	selWindowNumber := objc.RegisterName("windowNumber")
	winNum := int(nsWindow.Send(selWindowNumber))
	const nsEventTypeKeyDown = uintptr(10)
	return sendNewKeyEvent(
		objc.ID(objc.GetClass("NSEvent")),
		selKeyEv,
		nsEventTypeKeyDown,
		cocoa.NSPoint{},
		flags,
		float64(0),
		winNum,
		objc.ID(0),
		nsStr(chars),
		nsStr(chars),
		false,
		keyCode,
	)
}

func newTestMouseEvent(nsWindow objc.ID, eventType uintptr, x, y float64) objc.ID {
	initObjcRuntimeHelpers()
	selMouseEv := objc.RegisterName("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:")
	selWindowNumber := objc.RegisterName("windowNumber")
	winNum := int(nsWindow.Send(selWindowNumber))
	return sendNewMouseEv(
		objc.ID(objc.GetClass("NSEvent")),
		selMouseEv,
		eventType,
		cocoa.NSPoint{X: x, Y: y},
		uintptr(0),
		float64(0),
		winNum,
		objc.ID(0),
		int(1),
		int(1),
		float32(1.0),
	)
}

func TestMacOSOrderedKeyDownAndCommitMerge(t *testing.T) {
	initObjcRuntimeHelpers()
	w, err := ggwd.NewWindow(&ggwd.WindowOptions{
		Title:  "ggwd ordered keyDown test",
		Width:  320,
		Height: 200,
		Hidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	nsWindow := objc.ID(native.Handle(w))
	view := nsWindow.Send(objc.RegisterName("contentView"))
	w.SetTextInputEnabled(true)
	w.SetTextInputOrdered(true)
	w.SetTextInputContext("", "")
	ggwd.DrainEventsForTest()

	selKeyDown := objc.RegisterName("keyDown:")
	selSetMarked := objc.RegisterName("setMarkedText:selectedRange:replacementRange:")
	selInsertText := objc.RegisterName("insertText:replacementRange:")
	selUnmarkText := objc.RegisterName("unmarkText")
	selDoCommand := objc.RegisterName("doCommandBySelector:")
	selHasMarked := objc.RegisterName("hasMarkedText")
	selAutorelease := objc.RegisterName("autorelease")
	nsStr := func(s string) objc.ID {
		return cocoa.NSString_alloc().InitWithUTF8String(s).ID.Send(selAutorelease)
	}
	noRange := nsRange{Location: uintptr(math.MaxInt), Length: 0}

	const (
		keyCodeA      uint16 = 0x00
		keyCodeJ      uint16 = 0x26
		keyCodeReturn uint16 = 0x24
		keyCodePeriod uint16 = 0x2F
		keyCodeEscape uint16 = 0x35
		keyCodeF1     uint16 = 0x7A
		keyCodeLeft   uint16 = 0x7b
		flagControl          = uintptr(1 << 18)
		flagCommand          = uintptr(1 << 20)
	)

	// 1. Real NSTextInputContext: plain 'a' emits TextEvent BEFORE KeyEvent(ConsumedByIME: true).
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "a", keyCodeA, 0))
	})
	evs := ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("plain 'a' events = %#v, want 2 events", evs)
	}
	te, ok0 := evs[0].(ggwd.TextEvent)
	ke, ok1 := evs[1].(ggwd.KeyEvent)
	if !ok0 || !ok1 || te.Text != "a" || te.Seq == 0 || ke.Key != ggwd.KeyA || !ke.Pressed || !ke.ConsumedByIME {
		t.Fatalf("plain 'a' order/fields = %#v", evs)
	}
	seqA := te.Seq

	// 2. Real NSTextInputContext: Return triggers doCommandBySelector:insertNewline:,
	// so ConsumedByIME MUST be false even though [NSTextInputContext handleEvent:] returns YES.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "\r", keyCodeReturn, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("Return events = %#v, want 1", evs)
	}
	if rke, ok := evs[0].(ggwd.KeyEvent); !ok || rke.Key != ggwd.KeyEnter || !rke.Pressed || rke.ConsumedByIME {
		t.Fatalf("Return keyEvent = %#v, want ConsumedByIME=false", evs[0])
	}

	// 3. Real NSTextInputContext: Left arrow -> ConsumedByIME=false.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "\uF702", keyCodeLeft, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("Left events = %#v, want 1", evs)
	}
	if lke, ok := evs[0].(ggwd.KeyEvent); !ok || lke.Key != ggwd.KeyArrowLeft || lke.ConsumedByIME {
		t.Fatalf("Left keyEvent = %#v, want ConsumedByIME=false", evs[0])
	}

	// 3b. Real NSTextInputContext: unbound function key F1 (U+F704) -> ConsumedByIME=false.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "\uF704", keyCodeF1, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("F1 events = %#v, want 1", evs)
	}
	if fke, ok := evs[0].(ggwd.KeyEvent); !ok || fke.Key != ggwd.KeyF1 || fke.ConsumedByIME {
		t.Fatalf("F1 keyEvent = %#v, want KeyF1 with ConsumedByIME=false", evs[0])
	}

	// 4. Marked text + Cmd+Return commits marked text cleanly BEFORE KeyEvent(Meta, Enter).
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("한"), nsRange{Location: 1, Length: 0}, noRange)
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "\r", keyCodeReturn, flagCommand))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 3 {
		t.Fatalf("Cmd+Return while marked events = %#v, want [Comp, Text, Key]", evs)
	}
	c0, ok0 := evs[0].(ggwd.CompositionEvent)
	t1, ok1 := evs[1].(ggwd.TextEvent)
	k2, ok2 := evs[2].(ggwd.KeyEvent)
	if !ok0 || !ok1 || !ok2 || c0.Text != "한" || c0.Done || t1.Text != "한" || t1.Seq <= c0.Seq || c0.Seq <= seqA || k2.Key != ggwd.KeyEnter || !k2.Modifiers.Meta || k2.ConsumedByIME {
		t.Fatalf("Cmd+Return while marked = %#v", evs)
	}
	var stillMarked bool
	ggwd.RunOnMainThreadForTest(func() {
		stillMarked = cocoa.Send[bool](view, selHasMarked)
	})
	if stillMarked {
		t.Fatal("hasMarkedText still true after Cmd+Return shortcut cleanup")
	}

	// 5. Selector-driven mock NSTextInputContext scenarios on the real GLFWContentView.
	origClass := objcGetClass(view)
	mockCtx := objc.ID(mockInputContextClass()).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
	defer func() {
		ggwd.RunOnMainThreadForTest(func() {
			mockIMEHandlerMu.Lock()
			delete(mockViewCtxs, view)
			delete(mockIMEHandlers, mockCtx)
			mockIMEHandlerMu.Unlock()
			objcSetClass(view, origClass)
			mockCtx.Send(objc.RegisterName("release"))
		})
	}()
	ggwd.RunOnMainThreadForTest(func() {
		mockIMEHandlerMu.Lock()
		mockViewCtxs[view] = mockCtx
		mockIMEHandlerMu.Unlock()
		objcSetClass(view, mockViewClass())
	})

	// 5a. Commit + next marked text in one handleEvent: suppresses redundant empty Done.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("하"), nsRange{Location: 1, Length: 0}, noRange)
	})
	ggwd.DrainEventsForTest()
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool {
		view.Send(selInsertText, nsStr("하"), noRange)
		view.Send(selSetMarked, nsStr("가"), nsRange{Location: 1, Length: 0}, noRange)
		return true
	}
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "k", keyCodeA, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 3 {
		t.Fatalf("5a commit+mark events = %#v, want [Text, Comp, Key]", evs)
	}
	st0, ok0 := evs[0].(ggwd.TextEvent)
	sc1, ok1 := evs[1].(ggwd.CompositionEvent)
	sk2, ok2 := evs[2].(ggwd.KeyEvent)
	if !ok0 || !ok1 || !ok2 || st0.Text != "하" || sc1.Text != "가" || sc1.Done || sc1.Seq != st0.Seq+1 || !sk2.ConsumedByIME {
		t.Fatalf("5a commit+mark = %#v", evs)
	}

	// 5b. Ctrl+J while composing reaches IME first and marks ConsumedByIME=true.
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool {
		view.Send(selSetMarked, nsStr("か"), nsRange{Location: 1, Length: 0}, noRange)
		return true
	}
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "j", keyCodeJ, flagControl))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("5b Ctrl+J while marked = %#v, want [Comp, Key]", evs)
	}
	if cc, ok := evs[0].(ggwd.CompositionEvent); !ok || cc.Text != "か" {
		t.Fatalf("5b comp = %#v", evs[0])
	}
	if ck, ok := evs[1].(ggwd.KeyEvent); !ok || ck.Key != ggwd.KeyJ || !ck.Modifiers.Ctrl || !ck.ConsumedByIME {
		t.Fatalf("5b key = %#v", evs[1])
	}

	// 5c. Korean commit + doCommandBySelector:insertNewline: -> TextEvent before KeyEvent(ConsumedByIME: false).
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool {
		view.Send(selInsertText, nsStr("か"), noRange)
		view.Send(selDoCommand, objc.RegisterName("insertNewline:"))
		return true
	}
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "\r", keyCodeReturn, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("5c commit+doCommand = %#v, want [Text, Key]", evs)
	}
	if ct, ok := evs[0].(ggwd.TextEvent); !ok || ct.Text != "か" {
		t.Fatalf("5c text = %#v", evs[0])
	}
	if ck, ok := evs[1].(ggwd.KeyEvent); !ok || ck.Key != ggwd.KeyEnter || ck.ConsumedByIME {
		t.Fatalf("5c key = %#v, want ConsumedByIME=false", evs[1])
	}

	// 5d. Candidate popup key consumed without markedText change -> KeyEvent(ConsumedByIME: true).
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool { return true }
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "\uF701", keyCodeLeft, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("5d candidate key = %#v, want 1 KeyEvent", evs)
	}
	if ck, ok := evs[0].(ggwd.KeyEvent); !ok || !ck.ConsumedByIME {
		t.Fatalf("5d key = %#v, want ConsumedByIME=true", evs[0])
	}

	// 5e. Standalone unmarkText (Escape cancel) emits Composition(Done: true) before KeyEvent(ConsumedByIME: true).
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("あ"), nsRange{Location: 1, Length: 0}, noRange)
	})
	ggwd.DrainEventsForTest()
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool {
		view.Send(selUnmarkText)
		return true
	}
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "\u001B", keyCodeEscape, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("5e cancel unmark = %#v, want [Comp(Done), Key]", evs)
	}
	if cc, ok := evs[0].(ggwd.CompositionEvent); !ok || !cc.Done || cc.Text != "" {
		t.Fatalf("5e comp = %#v", evs[0])
	}
	if ck, ok := evs[1].(ggwd.KeyEvent); !ok || ck.Key != ggwd.KeyEscape || !ck.ConsumedByIME {
		t.Fatalf("5e key = %#v", evs[1])
	}

	// 5f. Unmarked Ctrl+J bypasses IME handleEvent: and emits ConsumedByIME=false.
	handleCalls := 0
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool {
		handleCalls++
		return true
	}
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "j", keyCodeJ, flagControl))
	})
	if handleCalls != 0 {
		t.Fatalf("unmarked Ctrl+J called handleEvent %d times, want 0", handleCalls)
	}
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("5f unmarked Ctrl+J events = %#v, want 1 KeyEvent", evs)
	}
	if ck, ok := evs[0].(ggwd.KeyEvent); !ok || ck.Key != ggwd.KeyJ || !ck.Modifiers.Ctrl || ck.ConsumedByIME {
		t.Fatalf("5f key = %#v, want Ctrl+J with ConsumedByIME=false", evs[0])
	}

	// 5g. ordered==true outside keyDown transaction (orderedTx==nil): insertText: suppresses
	// unmarkText's preceding Done via committingText.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("한"), nsRange{Location: 1, Length: 0}, noRange)
	})
	ggwd.DrainEventsForTest()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selInsertText, nsStr("한"), noRange)
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("5g direct insertText events = %#v, want single TextEvent (no preceding Done)", evs)
	}
	if ct, ok := evs[0].(ggwd.TextEvent); !ok || ct.Text != "한" {
		t.Fatalf("5g text = %#v, want Text(한)", evs[0])
	}

	// 5h. Cmd+. via performKeyEquivalent: while marked cleans up marked text first.
	selPerformKeyEq := objc.RegisterName("performKeyEquivalent:")
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("가"), nsRange{Location: 1, Length: 0}, noRange)
	})
	ggwd.DrainEventsForTest()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selPerformKeyEq, newTestKeyEvent(nsWindow, ".", keyCodePeriod, flagCommand))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("5h Cmd+. events = %#v, want [Text(가), Key(Meta+.)]", evs)
	}
	if ct, ok := evs[0].(ggwd.TextEvent); !ok || ct.Text != "가" {
		t.Fatalf("5h first event = %#v, want Text(가)", evs[0])
	}
	if ck, ok := evs[1].(ggwd.KeyEvent); !ok || ck.Key != ggwd.KeyPeriod || !ck.Modifiers.Meta || ck.ConsumedByIME {
		t.Fatalf("5h key = %#v, want Meta+Period ConsumedByIME=false", evs[1])
	}

	// 5i. textEnabled=false && ordered=true keyDown emits KeyEvent(ConsumedByIME: false) + TextEvent.
	w.SetTextInputEnabled(false)
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "a", keyCodeA, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("5i disabled ordered events = %#v, want [Key, Text]", evs)
	}
	if dk, ok := evs[0].(ggwd.KeyEvent); !ok || dk.Key != ggwd.KeyA || dk.ConsumedByIME {
		t.Fatalf("5i key = %#v, want KeyA ConsumedByIME=false", evs[0])
	}
	if dt, ok := evs[1].(ggwd.TextEvent); !ok || dt.Text != "a" {
		t.Fatalf("5i text = %#v, want Text(a)", evs[1])
	}
}

func TestMacOSOrderedFalseRegression(t *testing.T) {
	w, err := ggwd.NewWindow(&ggwd.WindowOptions{
		Title:  "ggwd ordered=false regression test",
		Width:  320,
		Height: 200,
		Hidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	nsWindow := objc.ID(native.Handle(w))
	view := nsWindow.Send(objc.RegisterName("contentView"))
	w.SetTextInputEnabled(true)
	w.SetTextInputContext("", "")
	ggwd.DrainEventsForTest()

	selKeyDown := objc.RegisterName("keyDown:")
	const keyCodeA uint16 = 0x00

	// Default ordered=false preserves v0.5.1 order: KeyEvent(ConsumedByIME: false) FIRST, TextEvent SECOND.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "a", keyCodeA, 0))
	})
	evs := ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("ordered=false events = %#v, want [Key, Text]", evs)
	}
	ke, ok0 := evs[0].(ggwd.KeyEvent)
	te, ok1 := evs[1].(ggwd.TextEvent)
	if !ok0 || !ok1 || ke.Key != ggwd.KeyA || !ke.Pressed || ke.ConsumedByIME || te.Text != "a" || te.Passthrough {
		t.Fatalf("ordered=false order/fields = %#v", evs)
	}

	selSetMarked := objc.RegisterName("setMarkedText:selectedRange:replacementRange:")
	selInsertText := objc.RegisterName("insertText:replacementRange:")
	selAutorelease := objc.RegisterName("autorelease")
	nsStr := func(s string) objc.ID {
		return cocoa.NSString_alloc().InitWithUTF8String(s).ID.Send(selAutorelease)
	}
	noRange := nsRange{Location: uintptr(math.MaxInt), Length: 0}
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("한"), nsRange{Location: 1, Length: 0}, noRange)
	})
	ggwd.DrainEventsForTest()

	// Return under ordered=false emits KeyEvent without ConsumedByIME.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selKeyDown, newTestKeyEvent(nsWindow, "\r", 0x24, 0))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("ordered=false Return events = %#v", evs)
	}
	if rke, ok := evs[0].(ggwd.KeyEvent); !ok || rke.Key != ggwd.KeyEnter || rke.ConsumedByIME {
		t.Fatalf("ordered=false Return key = %#v", evs[0])
	}
	// Commit "한" directly under ordered=false: unmark Done precedes TextEvent.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selInsertText, nsStr("한"), noRange)
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("ordered=false commit events = %#v, want [Comp(Done), Text]", evs)
	}
	if ce, ok := evs[0].(ggwd.CompositionEvent); !ok || !ce.Done || ce.Text != "" {
		t.Fatalf("ordered=false expected preceding Done, got %#v", evs[0])
	}
	if te2, ok := evs[1].(ggwd.TextEvent); !ok || te2.Text != "한" {
		t.Fatalf("ordered=false expected Text(한), got %#v", evs[1])
	}
}

func TestMacOSCandidateMousePairingAndAppClickPreservesMarkedText(t *testing.T) {
	initObjcRuntimeHelpers()
	w, err := ggwd.NewWindow(&ggwd.WindowOptions{
		Title:  "ggwd mouse pairing test",
		Width:  320,
		Height: 200,
		Hidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	nsWindow := objc.ID(native.Handle(w))
	view := nsWindow.Send(objc.RegisterName("contentView"))
	w.SetTextInputEnabled(true)
	w.SetTextInputOrdered(true)
	w.SetTextInputContext("", "")
	ggwd.DrainEventsForTest()

	selSetMarked := objc.RegisterName("setMarkedText:selectedRange:replacementRange:")
	selInsertText := objc.RegisterName("insertText:replacementRange:")
	selHasMarked := objc.RegisterName("hasMarkedText")
	selMouseDown := objc.RegisterName("mouseDown:")
	selMouseDragged := objc.RegisterName("mouseDragged:")
	selMouseUp := objc.RegisterName("mouseUp:")
	selAutorelease := objc.RegisterName("autorelease")
	nsStr := func(s string) objc.ID {
		return cocoa.NSString_alloc().InitWithUTF8String(s).ID.Send(selAutorelease)
	}
	noRange := nsRange{Location: uintptr(math.MaxInt), Length: 0}

	const (
		nsEventLeftDown    = uintptr(1)
		nsEventLeftUp      = uintptr(2)
		nsEventLeftDragged = uintptr(6)
	)

	// 1. App click while composing (real NSTextInputContext returns false) emits
	// MouseButtonEvent and does NOT discard marked text.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("한"), nsRange{Location: 1, Length: 0}, noRange)
	})
	ggwd.DrainEventsForTest()

	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selMouseDown, newTestMouseEvent(nsWindow, nsEventLeftDown, 30, 40))
		view.Send(selMouseUp, newTestMouseEvent(nsWindow, nsEventLeftUp, 30, 40))
	})
	evs := ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("app click events = %#v, want [MouseDown, MouseUp]", evs)
	}
	down, ok0 := evs[0].(ggwd.MouseButtonEvent)
	up, ok1 := evs[1].(ggwd.MouseButtonEvent)
	if !ok0 || !ok1 || !down.Pressed || up.Pressed {
		t.Fatalf("app click buttons = %#v", evs)
	}
	var stillMarked bool
	ggwd.RunOnMainThreadForTest(func() {
		stillMarked = cocoa.Send[bool](view, selHasMarked)
	})
	if !stillMarked {
		t.Fatal("app click discarded marked text; expected ggui Confirm+Reset to handle it")
	}

	// 2. Candidate UI consumes press -> paired dragged & up are also consumed with no
	// orphaned MouseButtonEvent or bogus lastMouseDown drag state.
	origClass := objcGetClass(view)
	mockCtx := objc.ID(mockInputContextClass()).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
	defer func() {
		ggwd.RunOnMainThreadForTest(func() {
			mockIMEHandlerMu.Lock()
			delete(mockViewCtxs, view)
			delete(mockIMEHandlers, mockCtx)
			mockIMEHandlerMu.Unlock()
			objcSetClass(view, origClass)
			mockCtx.Send(objc.RegisterName("release"))
		})
	}()
	ggwd.RunOnMainThreadForTest(func() {
		mockIMEHandlerMu.Lock()
		mockViewCtxs[view] = mockCtx
		mockIMEHandlerMu.Unlock()
		objcSetClass(view, mockViewClass())
	})

	var receivedTypes []uintptr
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(ev objc.ID) bool {
		tVal := uintptr(ev.Send(objc.RegisterName("type")))
		receivedTypes = append(receivedTypes, tVal)
		if tVal == nsEventLeftUp {
			view.Send(selInsertText, nsStr("漢字"), noRange)
		}
		return true
	}
	mockIMEHandlerMu.Unlock()

	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selMouseDown, newTestMouseEvent(nsWindow, nsEventLeftDown, 50, 60))
		view.Send(selMouseDragged, newTestMouseEvent(nsWindow, nsEventLeftDragged, 55, 65))
		view.Send(selMouseUp, newTestMouseEvent(nsWindow, nsEventLeftUp, 55, 65))
	})
	if native.MouseDownEvent(w) != 0 {
		t.Fatal("candidate click set native.MouseDownEvent")
	}
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("candidate click events = %#v, want only committed TextEvent", evs)
	}
	if te, ok := evs[0].(ggwd.TextEvent); !ok || te.Text != "漢字" {
		t.Fatalf("candidate click event = %#v, want TextEvent(漢字)", evs[0])
	}
	if len(receivedTypes) != 3 || receivedTypes[0] != nsEventLeftDown || receivedTypes[1] != nsEventLeftDragged || receivedTypes[2] != nsEventLeftUp {
		t.Fatalf("candidate mouse types = %v, want [down dragged up]", receivedTypes)
	}

	// Subsequent non-IME click flows normally to the app (pairing bit was cleared on up).
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool { return false }
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selMouseDown, newTestMouseEvent(nsWindow, nsEventLeftDown, 20, 20))
		view.Send(selMouseUp, newTestMouseEvent(nsWindow, nsEventLeftUp, 20, 20))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("post-candidate app click = %#v, want 2 MouseButtonEvents", evs)
	}

	// 3. H1: ordered characterIndexForPoint: returns NSNotFound; with before == "" and
	// marked text, an app click (handleEvent: inspects characterIndexForPoint: and returns false)
	// delivers both MouseButtonEvents without swallowing the click.
	selCharIdx := objc.RegisterName("characterIndexForPoint:")
	var charIdx uintptr
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("한"), nsRange{Location: 1, Length: 0}, noRange)
		charIdx = cocoa.Send[uintptr](view, selCharIdx, cocoa.NSPoint{X: 30, Y: 40})
	})
	if charIdx != uintptr(math.MaxInt) {
		t.Fatalf("ordered characterIndexForPoint: = %#x, want NSNotFound (%#x)", charIdx, uintptr(math.MaxInt))
	}
	ggwd.DrainEventsForTest()
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool {
		idx := cocoa.Send[uintptr](view, selCharIdx, cocoa.NSPoint{X: 30, Y: 40})
		return idx != uintptr(math.MaxInt) && idx < 1
	}
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selMouseDown, newTestMouseEvent(nsWindow, nsEventLeftDown, 30, 40))
		view.Send(selMouseUp, newTestMouseEvent(nsWindow, nsEventLeftUp, 30, 40))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("H1 before==\"\" marked app click = %#v, want 2 MouseButtonEvents", evs)
	}

	// 4. Medium 1: candidate click press followed by SetTextInputEnabled(false) before mouseUp:
	// must NOT emit an orphaned MouseButtonEvent(Release).
	mockIMEHandlerMu.Lock()
	mockIMEHandlers[mockCtx] = func(objc.ID) bool { return true }
	mockIMEHandlerMu.Unlock()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selMouseDown, newTestMouseEvent(nsWindow, nsEventLeftDown, 50, 60))
	})
	w.SetTextInputEnabled(false)
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selMouseUp, newTestMouseEvent(nsWindow, nsEventLeftUp, 50, 60))
	})
	evs = ggwd.DrainEventsForTest()
	for _, ev := range evs {
		if _, isMouse := ev.(ggwd.MouseButtonEvent); isMouse {
			t.Fatalf("orphaned MouseButtonEvent after disable during candidate click: %#v", evs)
		}
	}

	// 5. Low1: a candidate press whose mouseUp: never arrives (modal loop) must not leave its bit
	// set once text input is disabled: the next app click delivers both MouseButtonEvents.
	w.SetTextInputEnabled(true)
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("한"), nsRange{Location: 1, Length: 0}, noRange)
		view.Send(selMouseDown, newTestMouseEvent(nsWindow, nsEventLeftDown, 50, 60))
	})
	ggwd.DrainEventsForTest()
	w.SetTextInputEnabled(false)
	ggwd.DrainEventsForTest()
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selMouseDown, newTestMouseEvent(nsWindow, nsEventLeftDown, 20, 20))
		view.Send(selMouseUp, newTestMouseEvent(nsWindow, nsEventLeftUp, 20, 20))
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 2 {
		t.Fatalf("app click after a lost candidate mouseUp = %#v, want 2 MouseButtonEvents", evs)
	}
}

func TestMacOSResetTextInputAndSeqStaleGuard(t *testing.T) {
	initObjcRuntimeHelpers()
	w, err := ggwd.NewWindow(&ggwd.WindowOptions{
		Title:  "ggwd reset & stale guard test",
		Width:  320,
		Height: 200,
		Hidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	nsWindow := objc.ID(native.Handle(w))
	view := nsWindow.Send(objc.RegisterName("contentView"))
	w.SetTextInputEnabled(true)
	w.SetTextInputOrdered(true)
	w.SetTextInputContext("ab", "cd")
	ggwd.DrainEventsForTest()

	origClass := objcGetClass(view)
	mockCtx := objc.ID(mockInputContextClass()).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
	defer func() {
		ggwd.RunOnMainThreadForTest(func() {
			mockIMEHandlerMu.Lock()
			delete(mockViewCtxs, view)
			delete(mockIMEHandlers, mockCtx)
			delete(mockCtxDiscards, mockCtx)
			delete(mockCtxInvalid, mockCtx)
			mockIMEHandlerMu.Unlock()
			objcSetClass(view, origClass)
			mockCtx.Send(objc.RegisterName("release"))
		})
	}()
	ggwd.RunOnMainThreadForTest(func() {
		mockIMEHandlerMu.Lock()
		mockViewCtxs[view] = mockCtx
		mockIMEHandlerMu.Unlock()
		objcSetClass(view, mockViewClass())
	})

	selSetMarked := objc.RegisterName("setMarkedText:selectedRange:replacementRange:")
	selHasMarked := objc.RegisterName("hasMarkedText")
	selMarkedRange := objc.RegisterName("markedRange")
	selAttrSub := objc.RegisterName("attributedSubstringForProposedRange:actualRange:")
	selString := objc.RegisterName("string")
	selAutorelease := objc.RegisterName("autorelease")
	nsStr := func(s string) objc.ID {
		return cocoa.NSString_alloc().InitWithUTF8String(s).ID.Send(selAutorelease)
	}
	noRange := nsRange{Location: uintptr(math.MaxInt), Length: 0}
	querySub := func(loc, length uintptr) string {
		var out string
		ggwd.RunOnMainThreadForTest(func() {
			attr := objc.Send[objc.ID](view, selAttrSub, nsRange{Location: loc, Length: length}, uintptr(0))
			if attr != 0 {
				out = (cocoa.NSString{ID: attr.Send(selString)}).String()
			}
		})
		return out
	}

	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("한"), nsRange{Location: 1, Length: 0}, noRange)
	})
	evs := ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("events = %#v", evs)
	}
	seq1 := evs[0].(ggwd.CompositionEvent).Seq

	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("하"), nsRange{Location: 1, Length: 0}, noRange)
	})
	evs = ggwd.DrainEventsForTest()
	seq2 := evs[0].(ggwd.CompositionEvent).Seq
	if seq2 <= seq1 {
		t.Fatalf("expected seq2 (%d) > seq1 (%d)", seq2, seq1)
	}

	// Stale SetTextInputContextAt (seq1 < seq2) is ignored.
	w.SetTextInputContextAt("stale", "text", seq1)
	if got := querySub(0, 5); got != "ab하cd" {
		t.Fatalf("context after stale SetTextInputContextAt = %q, want \"ab하cd\"", got)
	}

	// Stale ResetTextInput(seq1) is skipped (preserves "하").
	w.ResetTextInput(seq1)
	var hasMarked bool
	ggwd.RunOnMainThreadForTest(func() {
		hasMarked = cocoa.Send[bool](view, selHasMarked)
	})
	if !hasMarked {
		t.Fatal("stale ResetTextInput(seq1) cleared markedText")
	}
	mockIMEHandlerMu.Lock()
	discards := mockCtxDiscards[mockCtx]
	mockIMEHandlerMu.Unlock()
	if discards != 0 {
		t.Fatalf("stale ResetTextInput called discardMarkedText %d times, want 0", discards)
	}

	// Up-to-date ResetTextInput(seq2) runs discardMarkedText + invalidateCharacterCoordinates + unmarkText.
	w.ResetTextInput(seq2)
	var mr nsRange
	ggwd.RunOnMainThreadForTest(func() {
		hasMarked = cocoa.Send[bool](view, selHasMarked)
		mr = objc.Send[nsRange](view, selMarkedRange)
	})
	if hasMarked || mr.Location != uintptr(math.MaxInt) {
		t.Fatalf("after ResetTextInput: hasMarked=%v, markedRange=%+v", hasMarked, mr)
	}
	mockIMEHandlerMu.Lock()
	discards = mockCtxDiscards[mockCtx]
	invalids := mockCtxInvalid[mockCtx]
	mockIMEHandlerMu.Unlock()
	if discards != 1 || invalids != 1 {
		t.Fatalf("ResetTextInput called discardMarkedText=%d, invalidateCharacterCoordinates=%d; want 1, 1", discards, invalids)
	}
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("ResetTextInput events = %#v, want 1 Done event", evs)
	}
	if ce, ok := evs[0].(ggwd.CompositionEvent); !ok || !ce.Done || ce.Text != "" || ce.Seq <= seq2 {
		t.Fatalf("ResetTextInput event = %#v", evs[0])
	}

	// SetTextInputContextAt(..., seq2) paired with the reset still applies cleanly.
	w.SetTextInputContextAt("xy", "zw", seq2)
	if got := querySub(0, 4); got != "xyzw" {
		t.Fatalf("context after ResetTextInput+SetTextInputContextAt = %q, want \"xyzw\"", got)
	}
}

func TestMacOSReplacedTextAndCaretInvalidation(t *testing.T) {
	initObjcRuntimeHelpers()
	w, err := ggwd.NewWindow(&ggwd.WindowOptions{
		Title:  "ggwd replaced text & caret invalidation test",
		Width:  320,
		Height: 200,
		Hidden: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	nsWindow := objc.ID(native.Handle(w))
	view := nsWindow.Send(objc.RegisterName("contentView"))
	delegate := nsWindow.Send(objc.RegisterName("delegate"))
	w.SetTextInputEnabled(true)
	w.SetTextInputOrdered(true)
	w.SetTextInputContext("가나", "다")
	ggwd.DrainEventsForTest()

	selSetMarked := objc.RegisterName("setMarkedText:selectedRange:replacementRange:")
	selInsertText := objc.RegisterName("insertText:replacementRange:")
	selAutorelease := objc.RegisterName("autorelease")
	nsStr := func(s string) objc.ID {
		return cocoa.NSString_alloc().InitWithUTF8String(s).ID.Send(selAutorelease)
	}

	// 1. setMarkedText replacing "나" (UTF-16 range [1, 1)) populates CompositionEvent.ReplacedText.
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selSetMarked, nsStr("매"), nsRange{Location: 1, Length: 0}, nsRange{Location: 1, Length: 1})
	})
	evs := ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("setMarkedText events = %#v, want 1 CompositionEvent", evs)
	}
	ce, ok := evs[0].(ggwd.CompositionEvent)
	if !ok || ce.Text != "매" || ce.Replacement == nil || *ce.Replacement != (ggwd.TextRange{Start: -3, End: 0}) || ce.ReplacedText != "나" {
		t.Fatalf("CompositionEvent = %#v, want Text=매 Replacement={-3,0} ReplacedText=나", evs[0])
	}

	// 2. insertText replacing "가" (UTF-16 range [0, 1)) in remaining context ("가", "다")
	// populates TextEvent.ReplacedText = "가".
	w.SetTextInputContext("가", "다")
	ggwd.RunOnMainThreadForTest(func() {
		view.Send(selInsertText, nsStr("담"), nsRange{Location: 0, Length: 1})
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("insertText events = %#v, want 1 TextEvent", evs)
	}
	te, ok := evs[0].(ggwd.TextEvent)
	if !ok || te.Text != "담" || te.Replacement == nil || *te.Replacement != (ggwd.TextRange{Start: -3, End: 0}) || te.ReplacedText != "가" {
		t.Fatalf("TextEvent = %#v, want Text=담 Replacement={-3,0} ReplacedText=가", evs[0])
	}

	// 2b. setMarkedText with empty text and replacementRange spanning before+after across 4-byte emoji
	// populates CompositionEvent.ReplacedText.
	w.SetTextInputContext("a😀", "한z")
	ggwd.RunOnMainThreadForTest(func() {
		// UTF-16: "a"(1) + "😀"(2) + "한"(1) + "z"(1); range [1, 3) covers "😀한".
		view.Send(selSetMarked, nsStr(""), nsRange{Location: 0, Length: 0}, nsRange{Location: 1, Length: 3})
	})
	evs = ggwd.DrainEventsForTest()
	if len(evs) != 1 {
		t.Fatalf("empty setMarkedText with replacement events = %#v, want 1 CompositionEvent", evs)
	}
	ce2, ok := evs[0].(ggwd.CompositionEvent)
	if !ok || ce2.Text != "" || ce2.Replacement == nil || *ce2.Replacement != (ggwd.TextRange{Start: -4, End: 3}) || ce2.ReplacedText != "😀한" {
		t.Fatalf("empty setMarkedText CompositionEvent = %#v, want Replacement={-4,3} ReplacedText=😀한", evs[0])
	}

	// 3. windowDidMove:, windowDidResize:, and viewDidChangeBackingProperties invalidate
	// character coordinates when textEnabled is true, and skip invalidation when textEnabled is false.
	origClass := objcGetClass(view)
	mockCtx := objc.ID(mockInputContextClass()).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
	defer func() {
		ggwd.RunOnMainThreadForTest(func() {
			mockIMEHandlerMu.Lock()
			delete(mockViewCtxs, view)
			delete(mockCtxInvalid, mockCtx)
			mockIMEHandlerMu.Unlock()
			objcSetClass(view, origClass)
			mockCtx.Send(objc.RegisterName("release"))
		})
	}()
	ggwd.RunOnMainThreadForTest(func() {
		mockIMEHandlerMu.Lock()
		mockViewCtxs[view] = mockCtx
		mockIMEHandlerMu.Unlock()
		objcSetClass(view, mockViewClass())
	})

	selWindowDidMove := objc.RegisterName("windowDidMove:")
	selWindowDidResize := objc.RegisterName("windowDidResize:")
	selViewDidChangeBacking := objc.RegisterName("viewDidChangeBackingProperties")
	selWindowDidBecomeKey := objc.RegisterName("windowDidBecomeKey:")
	selAppDidBecomeActive := objc.RegisterName("applicationDidBecomeActive:")

	ggwd.RunOnMainThreadForTest(func() {
		delegate.Send(selWindowDidMove, objc.ID(0))
		delegate.Send(selWindowDidResize, objc.ID(0))
		view.Send(selViewDidChangeBacking)
		delegate.Send(selWindowDidBecomeKey, objc.ID(0))
		nsApp := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
		if appDel := nsApp.Send(objc.RegisterName("delegate")); appDel != 0 {
			appDel.Send(selAppDidBecomeActive, objc.ID(0))
		}
	})
	mockIMEHandlerMu.Lock()
	invalids := mockCtxInvalid[mockCtx]
	mockIMEHandlerMu.Unlock()
	if invalids != 3 {
		t.Fatalf("invalidateCharacterCoordinates count (enabled) = %d, want 3", invalids)
	}

	w.SetTextInputEnabled(false)
	ggwd.RunOnMainThreadForTest(func() {
		mockIMEHandlerMu.Lock()
		mockCtxInvalid[mockCtx] = 0
		mockIMEHandlerMu.Unlock()
		delegate.Send(selWindowDidMove, objc.ID(0))
		delegate.Send(selWindowDidResize, objc.ID(0))
		view.Send(selViewDidChangeBacking)
	})
	mockIMEHandlerMu.Lock()
	invalids = mockCtxInvalid[mockCtx]
	mockIMEHandlerMu.Unlock()
	if invalids != 0 {
		t.Fatalf("invalidateCharacterCoordinates count (disabled) = %d, want 0", invalids)
	}
}
