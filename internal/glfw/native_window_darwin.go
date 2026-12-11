// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package glfw

import (
	"sync"
	"unicode/utf16"

	"github.com/ebitengine/purego/objc"
	"github.com/ironpark/ggwd/internal/cocoa"
)

const (
	nsTextCursorAccessoryPlacementUnspecified = 0
	nsTextCursorAccessoryPlacementInvisible   = 3
)

func (w *Window) platformEnableDrag() error { return nil }

func (w *Window) platformSetTextInputEnabled(enabled bool) {
	if !enabled {
		// Read super's inputContext directly because our overridden
		// inputContext already returns nil while textEnabled is false.
		if ctx := w.platform.view.SendSuper(sel_inputContext); ctx != 0 {
			ctx.Send(sel_discardMarkedText)
			ctx.Send(sel_invalidateCharacterCoordinates)
			ctx.Send(sel_deactivate)
		}
		w.platform.view.Send(sel_unmarkText)
	} else {
		w.platform.object.Send(sel_makeFirstResponder, w.platform.view)
		if ctx := w.platform.view.Send(sel_inputContext); ctx != 0 {
			if byte(cocoa.MsgSend0(w.platform.object, sel_isKeyWindow)) != 0 {
				ctx.Send(sel_activate)
			}
			ctx.Send(sel_invalidateCharacterCoordinates)
		}
	}
}

func (w *Window) platformResetTextInput() {
	if w.platform.view == 0 {
		return
	}
	wasComposing := w.native.composing
	w.native.discardingIME = true
	var ctx objc.ID
	if w.native.textEnabled {
		ctx = w.platform.view.Send(sel_inputContext)
	} else {
		ctx = w.platform.view.SendSuper(sel_inputContext)
	}
	if ctx != 0 {
		ctx.Send(sel_discardMarkedText)
		ctx.Send(sel_invalidateCharacterCoordinates)
		if w.native.resetNeedsReactivate && w.native.textEnabled {
			ctx.Send(sel_deactivate)
			if byte(cocoa.MsgSend0(w.platform.object, sel_isKeyWindow)) != 0 {
				ctx.Send(sel_activate)
			}
		}
	}
	w.platform.view.Send(sel_unmarkText)
	w.native.discardingIME = false
	if wasComposing {
		w.inputComposition("", 0, 0, true)
	}
}

// classifyIMEKey decides whether a native keyDown event was consumed by the IME.
func classifyIMEKey(doCommand, handled, producedIME, wasComposing, stillComposing bool) bool {
	return !doCommand && (handled || producedIME)
}

func (w *Window) hasMarkedText() bool {
	return w.platform.markedText != 0 && cocoa.Send[uintptr](w.platform.markedText, sel_length) > 0
}

func (w *Window) commitOrDiscardMarkedForShortcut() {
	marked := w.markedString()
	wasComposing := w.native.composing
	w.native.discardingIME = true
	if ctx := w.platform.view.Send(sel_inputContext); ctx != 0 {
		ctx.Send(sel_discardMarkedText)
		ctx.Send(sel_invalidateCharacterCoordinates)
	} else if ctx := w.platform.view.SendSuper(sel_inputContext); ctx != 0 {
		ctx.Send(sel_discardMarkedText)
		ctx.Send(sel_invalidateCharacterCoordinates)
	}
	if w.platform.markedText != 0 {
		w.platform.markedText.Send(sel_release)
		w.platform.markedText = 0
	}
	w.native.selectionStart, w.native.selectionEnd = 0, 0
	w.native.composing = false
	w.native.discardingIME = false

	if marked != "" && w.native.textEnabled && w.native.text != nil {
		w.native.text(marked, 0, 0, false, false, "", w.nextIMESeq())
		w.native.before += marked
		return
	}
	if wasComposing {
		w.inputComposition("", 0, 0, true)
	}
}

func (w *Window) platformSetTextInputRect() {
	if ctx := w.platform.view.Send(sel_inputContext); ctx != 0 {
		ctx.Send(sel_invalidateCharacterCoordinates)
	}
}

// hasVisibleTextRect reports whether native text input is enabled and the
// caret rectangle is non-empty and intersects the view's bounds. When false,
// macOS hides cursor-anchored input indicators rather than placing them at a
// stale or offscreen position.
func (w *Window) hasVisibleTextRect() bool {
	if !w.native.textEnabled {
		return false
	}
	r := w.native.textRect
	if r[2] <= 0 && r[3] <= 0 {
		return false
	}
	bounds := cocoa.SendRect(w.platform.view, sel_bounds)
	return r[0]+r[2] > 0 && r[0] < bounds.Size.Width && r[1]+r[3] > 0 && r[1] < bounds.Size.Height
}

// inputCharacters commits the characters of s, skipping the function-key
// private-use range AppKit puts in a key event's characters.
func (w *Window) inputCharacters(s string, mods ModifierKey, plain bool) {
	for _, r := range s {
		if r >= 0xf700 && r <= 0xf7ff {
			continue
		}
		w.inputChar(r, mods, plain)
	}
}

func (w *Window) textInputRect() cocoa.NSRect {
	r := w.native.textRect
	bounds := cocoa.SendRect(w.platform.view, sel_bounds)
	rect := cocoa.NSRect{Origin: cocoa.NSPoint{X: r[0], Y: bounds.Size.Height - r[1] - r[3]}, Size: cocoa.CGSize{Width: r[2], Height: r[3]}}
	rect = cocoa.Send[cocoa.NSRect](w.platform.view, sel_convertRect_toView, rect, objc.ID(0))
	return cocoa.SendRectRect(w.platform.object, sel_convertRectToScreen, rect)
}

// cocoaDrag reports one phase of a file drag. The pasteboard is read when the
// drag enters and the paths are kept for the moves that follow, which AppKit
// sends continuously; the pasteboard cannot change during a drag session.
func cocoaDrag(self, sender objc.ID, phase int) uintptr {
	w := getGoWindow(self)
	if w == nil {
		return 0
	}
	r := cocoa.SendRect(self, sel_bounds)
	p := cocoa.Send[cocoa.NSPoint](sender, sel_draggingLocation)
	p = cocoa.Send[cocoa.NSPoint](self, sel_convertPoint_fromView, p, objc.ID(0))
	if phase == DragEntered {
		w.native.dragPaths = cocoaDragPaths(sender)
	}
	paths := w.native.dragPaths
	if f := w.native.drag; f != nil {
		f(phase, p.X, r.Size.Height-p.Y, paths)
	}
	if phase == DragExited || phase == DragEnded {
		w.native.dragPaths = nil
	}
	if len(paths) == 0 {
		return 0
	}
	return 1 // NSDragOperationCopy
}

// dragURLQuery is the class list and options of a file-URL pasteboard read,
// built once and retained.
var dragURLQuery = sync.OnceValues(func() (classes, options objc.ID) {
	classes = objc.ID(class_NSArray).Send(sel_arrayWithObject, objc.ID(class_NSURL)).Send(sel_retain)
	yes := objc.ID(objc.GetClass("NSNumber")).Send(sel_numberWithBool, true)
	options = objc.ID(objc.GetClass("NSDictionary")).Send(sel_dictionaryWithObject_forKey, uintptr(yes), uintptr(nsPasteboardURLReadingFileURLsOnlyKey)).Send(sel_retain)
	return classes, options
})

// cocoaDragPaths returns the file paths on a drag's pasteboard, through
// fileSystemRepresentation so that HFS+ normalization is handled.
func cocoaDragPaths(sender objc.ID) []string {
	classes, options := dragURLQuery()
	urls := sender.Send(sel_draggingPasteboard).Send(sel_readObjectsForClasses_options, classes, uintptr(options))
	if urls == 0 {
		return nil
	}
	var paths []string
	for i, n := 0, int(urls.Send(sel_count)); i < n; i++ {
		if p := urls.Send(sel_objectAtIndex, i).Send(sel_fileSystemRepresentation); p != 0 {
			paths = append(paths, goStringFromCString(uintptr(p)))
		}
	}
	return paths
}

var accessibilityClass = sync.OnceValue(func() objc.Class {
	c, err := objc.RegisterClass("GGWDAccessibilityView", objc.GetClass("NSView"), nil, nil, []objc.MethodDef{
		{Cmd: objc.RegisterName("hitTest:"), Fn: func(objc.ID, objc.SEL, cocoa.NSPoint) objc.ID { return 0 }},
		{Cmd: objc.RegisterName("isAccessibilityElement"), Fn: func(objc.ID, objc.SEL) bool { return false }},
		{Cmd: objc.RegisterName("accessibilityRole"), Fn: func(objc.ID, objc.SEL) objc.ID {
			return cocoa.NSString_alloc().InitWithUTF8String("AXGroup").ID.Send(sel_autorelease)
		}},
		{Cmd: objc.RegisterName("accessibilityChildren"), Fn: func(self objc.ID, _ objc.SEL) objc.ID {
			if w := getGoWindow(self); w != nil && w.native.accessibilityChildren != nil {
				return objc.ID(w.native.accessibilityChildren())
			}
			return objc.ID(class_NSArray).Send(sel_array)
		}},
		{Cmd: objc.RegisterName("accessibilityHitTest:"), Fn: func(self objc.ID, _ objc.SEL, p cocoa.NSPoint) objc.ID {
			if w := getGoWindow(self); w != nil && w.native.accessibilityHitTest != nil {
				return objc.ID(w.native.accessibilityHitTest(p.X, p.Y))
			}
			return 0
		}},
	})
	if err != nil {
		panic(err)
	}
	return c
})

func (w *Window) platformAccessibilityView() uintptr {
	if w.native.accessibilityView != 0 {
		return w.native.accessibilityView
	}
	v := objc.ID(accessibilityClass()).Send(sel_alloc).Send(sel_init)
	v.Send(sel_setFrame, cocoa.SendRect(w.platform.view, sel_bounds))
	v.Send(sel_setAutoresizingMask, uint(2|16))
	theGoWindows[v] = w
	w.platform.view.Send(sel_addSubview, v)
	v.Send(sel_release) // The content view owns its lifetime.
	w.native.accessibilityView = uintptr(v)
	return uintptr(v)
}

func (w *Window) markedString() string {
	if w.platform.markedText == 0 {
		return ""
	}
	return (cocoa.NSString{ID: w.platform.markedText.Send(sel_string)}).String()
}

// nativeReplacementOffsets converts an NSTextInputClient UTF-16 replacementRange
// against (before + marked + after) into UTF-8 byte offsets relative to the caret.
func nativeReplacementOffsets(before, marked, after string, replacement nsRange) (start, end int, replace bool) {
	if replacement.Location >= uintptr(^uint(0)>>1) {
		return 0, 0, false
	}
	prefix := utf16Length(before)
	mark := utf16Length(marked)
	offset := func(pos int) int {
		if pos <= prefix {
			return utf16ByteOffset(before, pos) - len(before)
		}
		if pos >= prefix+mark {
			return utf16ByteOffset(after, pos-prefix-mark)
		}
		return 0
	}
	start = offset(int(replacement.Location))
	end = offset(int(replacement.Location + replacement.Length))
	if end < start {
		end = start
	}
	return start, end, true
}

func (w *Window) setNativeMarkedText(str objc.ID, selected, replacement nsRange) {
	rawID := str
	isAttributed := str != 0 && str.Send(sel_isKindOfClass, objc.ID(class_NSAttributedString)) != 0
	if isAttributed {
		rawID = str.Send(sel_string)
	}
	var text string
	if rawID != 0 {
		text = (cocoa.NSString{ID: rawID}).String()
	}

	before, after := w.native.before, w.native.after
	oldMarked := w.markedString()
	wasComposing := w.native.composing

	selStartUTF16 := int(selected.Location)
	selEndUTF16 := int(selected.Location + selected.Length)
	spliced := false
	replStart, replEnd, hasRepl := 0, 0, false
	var replacedText string

	if replacement.Location < uintptr(^uint(0)>>1) {
		prefix := utf16Length(before)
		mark := utf16Length(oldMarked)
		rStart := max(0, int(replacement.Location))
		rEnd := max(rStart, int(replacement.Location+replacement.Length))
		if mark > 0 && rStart >= prefix && rEnd <= prefix+mark {
			relStart, relEnd := rStart-prefix, rEnd-prefix
			if relStart > 0 || relEnd < mark {
				units := utf16.Encode([]rune(oldMarked))
				text = string(utf16.Decode(units[:relStart])) + text + string(utf16.Decode(units[relEnd:]))
				selStartUTF16 += relStart
				selEndUTF16 += relStart
				spliced = true
			}
		} else {
			s, e, _ := nativeReplacementOffsets(before, oldMarked, after, replacement)
			if s != 0 || e != 0 {
				replStart, replEnd, hasRepl = s, e, true
				combined := before + after
				lo := max(0, min(len(combined), len(before)+replStart))
				hi := max(lo, min(len(combined), len(before)+replEnd))
				replacedText = combined[lo:hi]
				w.native.before, w.native.after = combined[:lo], combined[hi:]
			}
		}
	}

	if w.platform.markedText != 0 {
		w.platform.markedText.Send(sel_release)
		w.platform.markedText = 0
	}

	if text == "" {
		w.native.selectionStart, w.native.selectionEnd = 0, 0
		if wasComposing || hasRepl {
			w.inputCompositionReplace("", 0, 0, replStart, replEnd, hasRepl, replacedText, wasComposing)
		}
		return
	}

	if isAttributed && !spliced {
		w.platform.markedText = objc.ID(class_NSMutableAttributedString).Send(sel_alloc).Send(sel_initWithAttributedString, str)
	} else {
		ns := cocoa.NSString_alloc().InitWithUTF8String(text)
		w.platform.markedText = objc.ID(class_NSMutableAttributedString).Send(sel_alloc).Send(sel_initWithString, ns.ID)
		ns.ID.Send(sel_release)
	}

	markLen := utf16Length(text)
	selStartUTF16 = min(max(selStartUTF16, 0), markLen)
	selEndUTF16 = min(max(selEndUTF16, selStartUTF16), markLen)
	w.native.selectionStart, w.native.selectionEnd = selStartUTF16, selEndUTF16
	w.inputCompositionReplace(
		text,
		utf16ByteOffset(text, selStartUTF16),
		utf16ByteOffset(text, selEndUTF16),
		replStart, replEnd, hasRepl, replacedText, false,
	)
}

func (w *Window) insertNativeText(text string, replacement nsRange) {
	// Control characters and function-key private-use characters remain KeyEvents.
	for _, r := range text {
		if r < 0x20 || (r >= 0xf700 && r <= 0xf7ff) {
			if tx := w.native.orderedTx; tx != nil {
				tx.doCommand = true
			}
			return
		}
	}
	before, after := w.native.before, w.native.after
	marked := w.markedString()
	start, end, replace := nativeReplacementOffsets(before, marked, after, replacement)
	replacedText := extractReplacedText(before, after, start, end, replace)
	if w.native.ordered && w.native.orderedTx == nil {
		w.native.committingText = true
		w.platform.view.Send(sel_unmarkText)
		w.native.committingText = false
	} else {
		w.platform.view.Send(sel_unmarkText)
	}
	w.emitNativeText(text, start, end, replace, replacedText)
	// AppKit can issue a commit and the next marked text in a single key event.
	// Keep its surrounding-text view current before the app drains the events.
	if replace {
		combined := before + after
		lo, hi := max(0, min(len(combined), len(before)+start)), max(0, min(len(combined), len(before)+end))
		w.native.before, w.native.after = combined[:lo]+text, combined[max(lo, hi):]
	} else {
		w.native.before += text
	}
}

// textInRange is the part of the text around the caret the IME sees, the
// context the field gave and the marked text between, that a UTF-16 range
// covers, clamped to it, and the range it does cover.
func (w *Window) textInRange(location, length int) (string, nsRange, bool) {
	marked := w.markedString()
	units := utf16.Encode([]rune(w.native.before + marked + w.native.after))
	if location < 0 || location > len(units) {
		return "", nsRange{}, false
	}
	end := min(location+max(length, 0), len(units))
	return string(utf16.Decode(units[location:end])), nsRange{Location: uintptr(location), Length: uintptr(end - location)}, true
}

func (w *Window) platformMouseDownEvent() uintptr {
	if w.platform.lastMouseDown == 0 {
		return 0
	}
	if objc.ID(objc.GetClass("NSEvent")).Send(sel_pressedMouseButtons)&1 == 0 {
		w.clearMouseDown()
		return 0
	}
	return uintptr(w.platform.lastMouseDown)
}

func (w *Window) platformCancelMousePress() {
	w.clearMouseDown()
	w.native.imeMouseButtons = 0
	for i := MouseButton(0); i <= MouseButtonLast; i++ {
		w.mouseButtons[i] = Release
	}
}

func (w *Window) handleCocoaMouseDown(self, event objc.ID, button MouseButton) {
	if w.native.ordered && w.native.textEnabled && w.hasMarkedText() {
		if ctx := self.Send(sel_inputContext); ctx != 0 {
			tx := w.beginKeyTransaction()
			handled := cocoa.Send[bool](ctx, sel_handleEvent, event)
			res := w.endKeyTransaction(tx, handled)
			w.flushIMEEvents(res)
			if handled {
				if button >= 0 && button <= MouseButtonLast {
					w.native.imeMouseButtons |= 1 << uint(button)
				}
				return
			}
		}
	}
	// The press goes to the app: whatever candidate press this button had is over,
	// even one whose mouseUp: never came (a modal loop) or that outlived text input.
	if button >= 0 && button <= MouseButtonLast {
		w.native.imeMouseButtons &^= 1 << uint(button)
	}
	if button == MouseButton1 {
		w.noteMouseDown(event)
	}
	flags := uintptr(event.Send(sel_modifierFlags))
	w.inputMouseClick(button, Press, translateFlags(flags))
}

func (w *Window) handleCocoaMouseDragged(self, event objc.ID, button MouseButton) {
	if button >= 0 && button <= MouseButtonLast && w.native.imeMouseButtons&(1<<uint(button)) != 0 {
		if ctx := self.Send(sel_inputContext); ctx != 0 {
			tx := w.beginKeyTransaction()
			_ = cocoa.Send[bool](ctx, sel_handleEvent, event)
			res := w.endKeyTransaction(tx, true)
			w.flushIMEEvents(res)
		}
		return
	}
	if button == MouseButton1 {
		w.noteMouseDown(event)
	}
	handleMouseMoved(w, event)
}

func (w *Window) handleCocoaMouseUp(self, event objc.ID, button MouseButton) {
	if button >= 0 && button <= MouseButtonLast && w.native.imeMouseButtons&(1<<uint(button)) != 0 {
		w.native.imeMouseButtons &^= 1 << uint(button)
		if ctx := self.Send(sel_inputContext); ctx != 0 {
			tx := w.beginKeyTransaction()
			_ = cocoa.Send[bool](ctx, sel_handleEvent, event)
			res := w.endKeyTransaction(tx, true)
			w.flushIMEEvents(res)
		}
		return
	}
	if button == MouseButton1 {
		w.clearMouseDown()
	}
	flags := uintptr(event.Send(sel_modifierFlags))
	w.inputMouseClick(button, Release, translateFlags(flags))
}

func (w *Window) platformExportWaylandHandle() (string, func()) { return "", func() {} }
func (w *Window) platformStartWaylandDrag([]DragOffer, func(bool)) error {
	return ErrDragUnsupported
}
func (w *Window) platformActivateWithToken(string) bool { return false }
