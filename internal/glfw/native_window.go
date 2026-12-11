// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin || freebsd || linux || netbsd || windows

package glfw

import (
	"errors"
	"unicode/utf16"
	"unicode/utf8"
)

// DragOffer pairs a MIME type with its payload bytes for an outbound Wayland
// drag-and-drop operation.
type DragOffer struct {
	MIME string
	Data []byte
}

var (
	// ErrDragUnsupported indicates that Wayland outbound drag-and-drop is not
	// supported on the active platform or window.
	ErrDragUnsupported = errors.New("glfw: wayland outbound drag unsupported")
	// ErrNoDragGesture indicates that no active pointer press or touch gesture
	// serial exists on the window to initiate a drag.
	ErrNoDragGesture = errors.New("glfw: no active drag gesture")
	// ErrDragInProgress indicates that an outbound Wayland drag is already active.
	ErrDragInProgress = errors.New("glfw: wayland drag already in progress")
)

// Native hooks belong to the window and are accessed only on the main thread.
type nativeWindowState struct {
	text                         func(text string, start, end int, replacement, passthrough bool, replacedText string, seq uint64)
	before, after                string
	drag                         func(phase int, x, y float64, paths []string)
	composition                  func(text string, start, end, replStart, replEnd int, replacement, done bool, replacedText string, seq uint64)
	getObject                    func(wparam, lparam uintptr) (uintptr, bool)
	accessibilityChildren        func() uintptr
	accessibilityHitTest         func(x, y float64) uintptr
	accessibilityView            uintptr
	textEnabled                  bool // true from creation; see newNativeWindowState
	ordered                      bool // opt-in chronological IME event ordering
	discardingIME                bool // true while tearing down platform IME state on disable/reset
	resettingIME                 bool // true inside ResetTextInput so its Done event does not advance imeUserSeq
	committingText               bool // true while insertNativeText clears marked state in ordered mode
	resetNeedsReactivate         bool // fallback toggle flag for macOS TSM reset verification
	imeSeq                       uint64
	imeUserSeq                   uint64
	imeMouseButtons              uint32
	textRect                     [4]float64
	selectionStart, selectionEnd int // the marked selection, in the platform's units
	composing                    bool
	dragPaths                    []string // the files of the drag in progress

	// While a key event is interpreted (ordered == false), the IME's text and composition
	// are held in deferred until it is known whether the IME passed the
	// key on as a command, which keyCommand records.
	inKey      bool
	keyCommand bool
	deferred   []func(passthrough bool)

	// Active IME transaction buffer when ordered == true.
	orderedTx *imeTransaction
}

type imeTxEventKind uint8

const (
	imeTxComposition imeTxEventKind = iota
	imeTxText
)

type imeTxEvent struct {
	kind         imeTxEventKind
	text         string
	start, end   int
	replStart    int
	replEnd      int
	replacement  bool
	replacedText string
	done         bool
	fromUnmark   bool
}

type imeTransaction struct {
	events       []imeTxEvent
	wasComposing bool
	doCommand    bool
	handled      bool
	producedIME  bool
	prev         *imeTransaction
}

// newNativeWindowState is the state of a fresh window: text input on, as a
// window without an app expects the platform's usual key interpretation.
func newNativeWindowState() nativeWindowState { return nativeWindowState{textEnabled: true} }

const (
	DragEntered = iota
	DragMoved
	DragExited
	DragEnded
)

func (w *Window) SetDragCallback(f func(phase int, x, y float64, paths []string)) error {
	w.native.drag = f
	return w.platformEnableDrag()
}

func (w *Window) SetCompositionCallback(f func(text string, start, end, replStart, replEnd int, replacement, done bool, replacedText string, seq uint64)) {
	w.native.composition = f
}

func (w *Window) nextIMESeq() uint64 {
	w.native.imeSeq++
	if !w.native.resettingIME {
		w.native.imeUserSeq = w.native.imeSeq
	}
	return w.native.imeSeq
}

// extractReplacedText returns the substring of (before + after) covered by the
// caret-relative UTF-8 byte offsets [start, end), snapping start down (floor)
// and end up (ceil) to valid UTF-8 rune boundaries, or empty when replace is false.
func extractReplacedText(before, after string, start, end int, replace bool) string {
	if !replace {
		return ""
	}
	combined := before + after
	lo := max(0, min(len(combined), len(before)+start))
	for lo > 0 && lo < len(combined) && !utf8.RuneStart(combined[lo]) {
		lo--
	}
	hi := max(lo, min(len(combined), len(before)+end))
	for hi > 0 && hi < len(combined) && !utf8.RuneStart(combined[hi]) {
		hi++
	}
	return combined[lo:hi]
}

func (w *Window) inputComposition(text string, start, end int, done bool) {
	w.inputCompositionReplace(text, start, end, 0, 0, false, "", done)
}

func (w *Window) inputCompositionReplace(text string, start, end, replStart, replEnd int, replacement bool, replacedText string, done bool) {
	w.inputCompositionInternal(text, start, end, replStart, replEnd, replacement, replacedText, done, false)
}

func (w *Window) inputUnmarkComposition() {
	w.inputCompositionInternal("", 0, 0, 0, 0, false, "", true, true)
}

func (w *Window) inputCompositionInternal(text string, start, end, replStart, replEnd int, replacement bool, replacedText string, done, fromUnmark bool) {
	w.native.composing = !done && text != ""
	if tx := w.native.orderedTx; tx != nil {
		tx.events = append(tx.events, imeTxEvent{
			kind:         imeTxComposition,
			text:         text,
			start:        start,
			end:          end,
			replStart:    replStart,
			replEnd:      replEnd,
			replacement:  replacement,
			replacedText: replacedText,
			done:         done,
			fromUnmark:   fromUnmark,
		})
		return
	}
	if f := w.native.composition; f != nil {
		w.emit(func(bool) { f(text, start, end, replStart, replEnd, replacement, done, replacedText, w.nextIMESeq()) })
	}
}

func (w *Window) SetTextInputEnabled(enabled bool) {
	if w.native.textEnabled == enabled {
		return
	}
	w.native.textEnabled = enabled
	w.platformSetTextInputEnabled(enabled)
}

func (w *Window) SetTextInputOrdered(ordered bool) {
	w.native.ordered = ordered
}

func (w *Window) ResetTextInput(upToSeq uint64) {
	if upToSeq != 0 && w.native.imeUserSeq > upToSeq {
		return
	}
	w.native.resettingIME = true
	defer func() { w.native.resettingIME = false }()
	w.platformResetTextInput()
}

func (w *Window) SetTextInputRect(x, y, width, height float64) {
	if w.native.textRect == [4]float64{x, y, width, height} {
		return
	}
	w.native.textRect = [4]float64{x, y, width, height}
	w.platformSetTextInputRect()
}

func (w *Window) SetGetObjectHandler(f func(wparam, lparam uintptr) (uintptr, bool)) {
	w.native.getObject = f
}

// The children callback returns an autoreleased NSArray, the hit test an
// NSAccessibilityElement. Both callbacks run synchronously on the main thread.
func (w *Window) SetAccessibilityHandlers(children func() uintptr, hitTest func(x, y float64) uintptr) {
	w.native.accessibilityChildren = children
	w.native.accessibilityHitTest = hitTest
}

func (w *Window) AccessibilityView() uintptr { return w.platformAccessibilityView() }

// MouseDownEvent returns the active initiating NSEvent for a left-button
// press or drag on macOS while the button is still down, or 0 elsewhere.
func (w *Window) MouseDownEvent() uintptr { return w.platformMouseDownEvent() }

// CancelMousePress releases native pointer capture / implicit grab and resets
// button press bookkeeping so an external OS drag session can take over cleanly.
func (w *Window) CancelMousePress() { w.platformCancelMousePress() }

// ExportWaylandHandle exports w's toplevel via zxdg_exporter_v2 on Wayland and
// returns the opaque handle string and a release function. Elsewhere it returns
// ("", noop).
func (w *Window) ExportWaylandHandle() (string, func()) { return w.platformExportWaylandHandle() }

// StartWaylandDrag initiates a copy-only outbound Wayland drag-and-drop session
// offering offers on w. Elsewhere it returns ErrDragUnsupported.
func (w *Window) StartWaylandDrag(offers []DragOffer, onEnd func(dropped bool)) error {
	return w.platformStartWaylandDrag(offers, onEnd)
}

// ActivateWithToken activates w's surface using an external xdg_activation_v1
// token on Wayland. Elsewhere it returns false.
func (w *Window) ActivateWithToken(token string) bool { return w.platformActivateWithToken(token) }

// utf16ByteOffset clamps a UTF-16 offset to a UTF-8 character boundary.
func utf16ByteOffset(text string, offset int) int {
	units := 0
	for i, r := range text {
		n := utf16.RuneLen(r)
		if units+n > offset {
			return i
		}
		units += n
	}
	return len(text)
}

func (w *Window) SetTextInputContext(before, after string) {
	w.setTextInputContext(before, after)
}

func (w *Window) SetTextInputContextAt(before, after string, seq uint64) {
	if seq < w.native.imeUserSeq {
		return
	}
	w.setTextInputContext(before, after)
}

func (w *Window) setTextInputContext(before, after string) {
	w.native.before, w.native.after = before, after
	if !w.native.composing {
		w.native.selectionStart, w.native.selectionEnd = 0, 0
	}
	w.platformSetTextInputContext()
}

func (w *Window) SetTextCallback(f func(string, int, int, bool, bool, string, uint64)) {
	w.native.text = f
}

func (w *Window) beginKeyTransaction() *imeTransaction {
	tx := &imeTransaction{
		wasComposing: w.native.composing,
		prev:         w.native.orderedTx,
	}
	w.native.orderedTx = tx
	return tx
}

func (w *Window) endKeyTransaction(tx *imeTransaction, handled bool) *imeTransaction {
	w.native.orderedTx = tx.prev
	tx.handled = handled
	// Merge commit-accompanying unmarkText empty Done into the following TextEvent commit
	// so no redundant empty Done precedes a commit.
	merged := tx.events[:0]
	for i, ev := range tx.events {
		if ev.kind == imeTxComposition && ev.fromUnmark && ev.done && ev.text == "" && !ev.replacement {
			if w.native.text != nil && i+1 < len(tx.events) && tx.events[i+1].kind == imeTxText {
				continue
			}
		}
		merged = append(merged, ev)
	}
	tx.events = merged
	tx.producedIME = len(tx.events) > 0
	return tx
}

func (w *Window) flushIMEEvents(tx *imeTransaction) {
	for _, ev := range tx.events {
		switch ev.kind {
		case imeTxComposition:
			if f := w.native.composition; f != nil {
				f(ev.text, ev.start, ev.end, ev.replStart, ev.replEnd, ev.replacement, ev.done, ev.replacedText, w.nextIMESeq())
			}
		case imeTxText:
			if f := w.native.text; f != nil {
				f(ev.text, ev.start, ev.end, ev.replacement, false, ev.replacedText, w.nextIMESeq())
			}
		}
	}
}

func (w *Window) emitNativeText(text string, start, end int, replace bool, replacedText string) {
	if tx := w.native.orderedTx; tx != nil {
		tx.events = append(tx.events, imeTxEvent{
			kind:         imeTxText,
			text:         text,
			start:        start,
			end:          end,
			replacement:  replace,
			replacedText: replacedText,
		})
		return
	}
	f := w.native.text
	if f == nil {
		return
	}
	if w.native.ordered {
		f(text, start, end, replace, false, replacedText, w.nextIMESeq())
		return
	}
	w.emit(func(pass bool) { f(text, start, end, replace, pass, replacedText, w.nextIMESeq()) })
}

// emit runs fn now, or once the key event being interpreted is, with
// whether the IME passed that key on.
func (w *Window) emit(fn func(passthrough bool)) {
	if w.native.inKey {
		w.native.deferred = append(w.native.deferred, fn)
		return
	}
	fn(false)
}

// interpretKey runs interpret, the platform's interpretation of a key
// event, and then hands on the text and composition it produced, noting
// with the text whether the key also went on as a command: an IME that
// commits and then passes the key on, as the macOS Korean one does with
// Enter, has not consumed it.
func (w *Window) interpretKey(interpret func()) {
	w.native.inKey, w.native.keyCommand = true, false
	interpret()
	w.native.inKey = false
	deferred, pass := w.native.deferred, w.native.keyCommand
	w.native.deferred = nil
	for _, fn := range deferred {
		fn(pass)
	}
}
func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}
