// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build freebsd || linux || netbsd

package glfw

import "testing"

func TestPreeditIsTheWindowsComposition(t *testing.T) {
	w := &Window{native: newNativeWindowState()}
	type comp struct {
		text       string
		start, end int
		done       bool
	}
	var got []comp
	w.SetCompositionCallback(func(text string, start, end, _, _ int, _, done bool, _ string, _ uint64) {
		got = append(got, comp{text, start, end, done})
	})
	w.inputPreedit() // nothing composed: no composition to end
	w.platform.preeditText = []rune("한")
	w.platform.preeditCaret = 1
	w.inputPreedit()
	w.clearPreedit()
	w.inputPreedit()
	want := []comp{{"한", 3, 3, false}, {"", 0, 0, true}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("compositions %+v; want %+v", got, want)
	}
}

func TestTextInputIsActiveWhileEnabled(t *testing.T) {
	w := &Window{native: newNativeWindowState()}
	if !w.textInputActive() {
		t.Fatal("a new window's text input is not active")
	}
	w.SetTextInputEnabled(false)
	if w.textInputActive() {
		t.Fatal("text input is active after it was disabled")
	}
	w.platform.textInputActiveCallback = func(*Window) bool { return true }
	if !w.textInputActive() {
		t.Fatal("the callback does not decide")
	}
}

func TestX11EmitXIMTextDropsDiscardedAndDeliversAtomically(t *testing.T) {
	w := &Window{native: newNativeWindowState()}
	var nativeTexts []string
	var charRunes []rune
	w.SetTextCallback(func(text string, _, _ int, _, _ bool, _ string, _ uint64) {
		nativeTexts = append(nativeTexts, text)
	})
	w.callbacks.character = func(_ *Window, char rune) {
		charRunes = append(charRunes, char)
	}

	// 1. Discarded composition from ResetInputContext must be dropped on the native path too.
	w.platform.discardedText = "한"
	w.emitXIMText("한", 0, true)
	if len(nativeTexts) != 0 || len(charRunes) != 0 {
		t.Fatalf("discarded text leaked: native=%v chars=%v", nativeTexts, charRunes)
	}

	// 2. Multi-rune commit delivers atomically via native.text without firing character per rune.
	w.native.composing = true
	w.platform.preeditText = []rune("안")
	w.emitXIMText("안녕", 0, true)
	if len(nativeTexts) != 1 || nativeTexts[0] != "안녕" {
		t.Fatalf("nativeTexts = %v, want [안녕]", nativeTexts)
	}
	if len(charRunes) != 0 {
		t.Fatalf("charRunes = %v, want empty when native.text is active", charRunes)
	}
	if w.native.composing {
		t.Fatal("composing remained true after commit")
	}

	// 3. Super chord (plain=false) suppresses text emission.
	w.emitXIMText("a", ModSuper, false)
	if len(nativeTexts) != 1 {
		t.Fatalf("Super chord emitted text: %v", nativeTexts)
	}
}
