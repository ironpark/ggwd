// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build darwin || freebsd || linux || netbsd || windows

package glfw

import "testing"

func TestUTF16ByteOffset(t *testing.T) {
	for _, tt := range []struct{ offset, want int }{{-1, 0}, {0, 0}, {1, 1}, {2, 4}, {3, 4}, {4, 8}, {5, 9}, {99, 9}} {
		if got := utf16ByteOffset("a한😀z", tt.offset); got != tt.want {
			t.Errorf("offset %d: got %d, want %d", tt.offset, got, tt.want)
		}
	}
	if got := utf16Length("a한😀z"); got != 5 {
		t.Fatalf("UTF-16 length = %d", got)
	}
}

func TestCompositionCallbacksBelongToWindow(t *testing.T) {
	var a, b Window
	var gotA, gotB []string
	a.SetCompositionCallback(func(text string, _, _, _, _ int, _, _ bool, _ string, _ uint64) { gotA = append(gotA, text) })
	b.SetCompositionCallback(func(text string, _, _, _, _ int, _, _ bool, _ string, _ uint64) { gotB = append(gotB, text) })
	a.inputComposition("한", 3, 3, false)
	b.inputComposition("日", 0, 3, false)
	a.inputComposition("", 0, 0, true)
	if len(gotA) != 2 || gotA[0] != "한" || gotA[1] != "" || len(gotB) != 1 || gotB[0] != "日" {
		t.Fatalf("callbacks crossed windows: %q / %q", gotA, gotB)
	}
	if a.native.composing || !b.native.composing {
		t.Fatal("ending one composition changed the other window")
	}
}

func TestExtractReplacedText(t *testing.T) {
	if got := extractReplacedText("안녕", "하세요", -3, 0, false); got != "" {
		t.Fatalf("replace=false got %q, want empty", got)
	}
	if got := extractReplacedText("안녕", "하세요", -3, 0, true); got != "녕" {
		t.Fatalf("before-caret got %q, want 녕", got)
	}
	if got := extractReplacedText("ab", "cd", -1, 1, true); got != "bc" {
		t.Fatalf("spanning caret got %q, want bc", got)
	}
	if got := extractReplacedText("ab", "cd", -99, 99, true); got != "abcd" {
		t.Fatalf("clamped got %q, want abcd", got)
	}
	// Mid-rune byte offsets snap start down (floor) and end up (ceil) across 3-byte Hangul and 4-byte emoji.
	if got := extractReplacedText("가나", "😀다", -2, 2, true); got != "나😀" {
		t.Fatalf("mid-rune snap got %q, want 나😀", got)
	}
}
