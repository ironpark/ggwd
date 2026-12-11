// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package glfw

import (
	"reflect"
	"testing"
)

func TestClassifyIMEKeyTable(t *testing.T) {
	// Named real-world cases first for clear diagnostics.
	cases := []struct {
		name           string
		doCommand      bool
		handled        bool
		producedIME    bool
		wasComposing   bool
		stillComposing bool
		want           bool
	}{
		{"plain_ascii_insert", false, true, true, false, false, true},
		{"hangul_compose_start", false, true, true, false, true, true},
		{"hangul_compose_update", false, true, true, true, true, true},
		{"hangul_commit_enter_passthrough", true, true, true, true, false, false},
		{"candidate_nav_no_marked_change", false, true, false, true, true, true},
		{"candidate_nav_idle_consumed", false, true, false, false, false, true},
		{"escape_cancel_unmark", false, true, true, true, false, true},
		{"arrow_left_command", true, true, false, false, false, false},
		{"option_left_word_command", true, true, false, false, false, false},
		{"unhandled_key", false, false, false, false, false, false},
		{"produced_without_handled_flag", false, false, true, false, true, true},
		{"command_even_with_still_composing", true, true, true, true, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyIMEKey(tc.doCommand, tc.handled, tc.producedIME, tc.wasComposing, tc.stillComposing)
			if got != tc.want {
				t.Fatalf("classifyIMEKey(%v, %v, %v, %v, %v) = %v, want %v",
					tc.doCommand, tc.handled, tc.producedIME, tc.wasComposing, tc.stillComposing, got, tc.want)
			}
		})
	}

	// Exhaustive 32-row truth table check.
	for mask := range 32 {
		doCommand := mask&1 != 0
		handled := mask&2 != 0
		producedIME := mask&4 != 0
		wasComposing := mask&8 != 0
		stillComposing := mask&16 != 0
		want := !doCommand && (handled || producedIME)
		got := classifyIMEKey(doCommand, handled, producedIME, wasComposing, stillComposing)
		if got != want {
			t.Fatalf("mask=%05b: classifyIMEKey = %v, want %v", mask, got, want)
		}
	}
}

func TestKeyTransactionUnmarkMergeAndSeq(t *testing.T) {
	w := &Window{native: newNativeWindowState()}
	w.SetTextInputOrdered(true)

	var log []any
	type compEv struct {
		text string
		done bool
		seq  uint64
	}
	type textEv struct {
		text string
		seq  uint64
	}
	w.SetCompositionCallback(func(text string, _, _, _, _ int, _ bool, done bool, _ string, seq uint64) {
		log = append(log, compEv{text: text, done: done, seq: seq})
	})
	w.SetTextCallback(func(text string, _, _ int, _, _ bool, _ string, seq uint64) {
		log = append(log, textEv{text: text, seq: seq})
	})

	// 1. Commit transaction: unmarkText immediately before Text("하") is merged;
	// following setMarkedText("가") stays separate.
	w.native.composing = true
	tx := w.beginKeyTransaction()
	w.inputUnmarkComposition()
	w.emitNativeText("하", 0, 0, false, "")
	w.inputCompositionReplace("가", 3, 3, 0, 0, false, "", false)
	res := w.endKeyTransaction(tx, true)
	w.flushIMEEvents(res)

	want := []any{
		textEv{text: "하", seq: 1},
		compEv{text: "가", done: false, seq: 2},
	}
	if !reflect.DeepEqual(log, want) {
		t.Fatalf("commit+mark log = %#v, want %#v", log, want)
	}
	if !res.producedIME || res.doCommand || !res.handled {
		t.Fatalf("unexpected tx result: %+v", *res)
	}

	// 2. Standalone unmarkText (cancel without Text) must still emit Done: true.
	log = nil
	tx2 := w.beginKeyTransaction()
	w.inputUnmarkComposition()
	res2 := w.endKeyTransaction(tx2, true)
	w.flushIMEEvents(res2)

	want2 := []any{compEv{text: "", done: true, seq: 3}}
	if !reflect.DeepEqual(log, want2) {
		t.Fatalf("standalone unmark log = %#v, want %#v", log, want2)
	}

	// 3. Nested transaction preserves outer transaction events.
	log = nil
	outer := w.beginKeyTransaction()
	w.inputComposition("a", 1, 1, false)
	inner := w.beginKeyTransaction()
	w.inputComposition("b", 1, 1, false)
	innerRes := w.endKeyTransaction(inner, true)
	w.flushIMEEvents(innerRes)
	w.emitNativeText("c", 0, 0, false, "")
	outerRes := w.endKeyTransaction(outer, true)
	w.flushIMEEvents(outerRes)
	wantNested := []any{
		compEv{text: "b", done: false, seq: 4},
		compEv{text: "a", done: false, seq: 5},
		textEv{text: "c", seq: 6},
	}
	if !reflect.DeepEqual(log, wantNested) {
		t.Fatalf("nested tx log = %#v, want %#v", log, wantNested)
	}

	// 4. Composition-only caller (SetTextCallback == nil) must NOT drop unmark Done.
	log = nil
	w.SetTextCallback(nil)
	w.native.composing = true
	tx3 := w.beginKeyTransaction()
	w.inputUnmarkComposition()
	w.emitNativeText("하", 0, 0, false, "")
	res3 := w.endKeyTransaction(tx3, true)
	w.flushIMEEvents(res3)
	want3 := []any{compEv{text: "", done: true, seq: 7}}
	if !reflect.DeepEqual(log, want3) {
		t.Fatalf("composition-only caller log = %#v, want %#v", log, want3)
	}
}

func TestOrderedFalseInterpretKeyPassthroughOrder(t *testing.T) {
	w := &Window{native: newNativeWindowState()}
	w.SetTextInputOrdered(false)

	var log []any
	type keyEv struct {
		key      Key
		consumed bool
	}
	type compEv struct {
		text string
		done bool
	}
	type textEv struct {
		text        string
		passthrough bool
	}
	w.callbacks.key = func(_ *Window, key Key, _ int, action Action, _ ModifierKey, consumed, _ bool) {
		if action == Press {
			log = append(log, keyEv{key: key, consumed: consumed})
		}
	}
	w.SetCompositionCallback(func(text string, _, _, _, _ int, _ bool, done bool, _ string, _ uint64) {
		log = append(log, compEv{text: text, done: done})
	})
	w.SetTextCallback(func(text string, _, _ int, _, passthrough bool, _ string, _ uint64) {
		log = append(log, textEv{text: text, passthrough: passthrough})
	})

	w.native.composing = true
	w.inputKey(KeyEnter, 0x24, Press, 0)
	w.interpretKey(func() {
		w.inputComposition("", 0, 0, true)
		w.emitNativeText("한", 0, 0, false, "")
		w.native.keyCommand = true
	})

	want := []any{
		keyEv{key: KeyEnter, consumed: false},
		compEv{text: "", done: true},
		textEv{text: "한", passthrough: true},
	}
	if !reflect.DeepEqual(log, want) {
		t.Fatalf("ordered=false interpretKey log = %#v, want %#v", log, want)
	}
}

func TestClassifyTISInputSourceAndKeyStamp(t *testing.T) {
	if classifyTISInputSource(false, 0, nil) {
		t.Fatal("direct keyboard layout classified as IME input source")
	}
	if classifyTISInputSource(true, 1, func(uintptr) bool { return true }) {
		t.Fatal("ASCII-capable input mode (e.g. Romaji) classified as IME input source")
	}
	if !classifyTISInputSource(true, 1, func(uintptr) bool { return false }) {
		t.Fatal("non-ASCII input mode (e.g. Korean/Hiragana/Pinyin) not classified as IME input source")
	}
	if !classifyTISInputSource(true, 0, func(uintptr) bool { return true }) {
		t.Fatal("input mode with nil ASCII-capable property not classified as IME input source")
	}

	// Verify inputKeyEx stamps darwinIMEInputSource onto key callbacks on the main thread.
	orig := darwinIMEInputSource.Load()
	defer darwinIMEInputSource.Store(orig)

	w := &Window{native: newNativeWindowState()}
	var got []bool
	w.callbacks.key = func(_ *Window, _ Key, _ int, _ Action, _ ModifierKey, _, imeInputSource bool) {
		got = append(got, imeInputSource)
	}
	darwinIMEInputSource.Store(false)
	w.inputKeyEx(KeyJ, 0x26, Press, 0, false)
	darwinIMEInputSource.Store(true)
	w.inputKeyEx(KeyJ, 0x26, Release, 0, false)
	if !reflect.DeepEqual(got, []bool{false, true}) {
		t.Fatalf("stamped IMEInputSource = %v, want [false true]", got)
	}

	// Verify initializeTIS loads all IME input-source symbols cleanly and queryCurrentIMEInputSource runs.
	origTIS := _glfw.platformWindow.tis
	defer func() { _glfw.platformWindow.tis = origTIS }()
	if err := initializeTIS(); err != nil {
		t.Fatalf("initializeTIS: %v", err)
	}
	tis := _glfw.platformWindow.tis
	if tis.CopyCurrentKeyboardInputSource == nil || tis.kPropertyInputSourceType == 0 ||
		tis.kPropertyInputSourceIsASCIICapable == 0 || tis.kTypeKeyboardInputMode == 0 ||
		tis.kTypeKeyboardInputMethodWithoutModes == 0 {
		t.Fatalf("TIS IME symbols not loaded: %+v", tis)
	}
	_ = queryCurrentIMEInputSource()
}

func TestSeqStaleGuardsAndResetTextInput(t *testing.T) {
	w := &Window{native: newNativeWindowState()}
	w.SetTextInputOrdered(true)

	var comps []uint64
	w.SetCompositionCallback(func(_ string, _, _, _, _ int, _ bool, _ bool, _ string, seq uint64) {
		comps = append(comps, seq)
	})

	// Seq 0 before any IME event succeeds.
	w.SetTextInputContextAt("init", "end", 0)
	if w.native.before != "init" || w.native.after != "end" {
		t.Fatalf("initial context = (%q, %q), want (init, end)", w.native.before, w.native.after)
	}

	// Simulate two user IME events -> imeSeq = 2, imeUserSeq = 2.
	w.inputComposition("ㅎ", 3, 3, false)
	w.inputComposition("하", 3, 3, false)
	if w.native.imeSeq != 2 || w.native.imeUserSeq != 2 {
		t.Fatalf("seq=(%d,%d), want (2,2)", w.native.imeSeq, w.native.imeUserSeq)
	}

	// Stale SetTextInputContextAt (seq 0 and 1 < 2) must be ignored.
	w.SetTextInputContextAt("stale0", "", 0)
	w.SetTextInputContextAt("stale1", "", 1)
	if w.native.before != "init" || w.native.after != "end" {
		t.Fatalf("stale context overwrote (%q, %q)", w.native.before, w.native.after)
	}

	// Stale ResetTextInput (upToSeq 1 < 2) must be skipped and keep composing=true.
	w.ResetTextInput(1)
	if !w.native.composing {
		t.Fatal("stale ResetTextInput(1) cleared composing")
	}

	// Up-to-date ResetTextInput (upToSeq == 2) runs; subsequent SetTextInputContextAt(..., 2) succeeds.
	w.ResetTextInput(2)
	w.SetTextInputContextAt("after-reset", "", 2)
	if w.native.before != "after-reset" || w.native.after != "" {
		t.Fatalf("context after reset = (%q, %q), want (after-reset, \"\")", w.native.before, w.native.after)
	}

	// Unsequenced backwards-compatible SetTextInputContext always applies.
	w.inputComposition("ㄴ", 3, 3, false) // imeUserSeq = 3
	w.SetTextInputContext("forced", "tail")
	if w.native.before != "forced" || w.native.after != "tail" {
		t.Fatalf("forced context = (%q, %q), want (forced, tail)", w.native.before, w.native.after)
	}

	// ResetTextInput(0) always resets regardless of imeUserSeq.
	w.ResetTextInput(0)
	if w.native.imeUserSeq != 3 {
		t.Fatalf("imeUserSeq = %d, want 3", w.native.imeUserSeq)
	}
}
