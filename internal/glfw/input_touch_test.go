// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The ggfx Authors

//go:build darwin || freebsd || linux || netbsd || windows

package glfw

import (
	"errors"
	"slices"
	"testing"
)

func TestTouchDecodePointer(t *testing.T) {
	for _, tc := range []struct {
		name           string
		wParam, lParam uintptr
		id, flags      uint16
		x, y           int16
	}{
		{name: "zero", wParam: 0x0000_0000, lParam: 0x0000_0000},
		{name: "positive position and contact flag", wParam: 0x0004_0001, lParam: 0x00C8_0064, id: 1, flags: 4, x: 100, y: 200},
		{name: "negative position", wParam: 0x0000_0002, lParam: 0xFFFE_FFFF, id: 2, x: -1, y: -2},
		{name: "minimum x and maximum y", wParam: 0x0000_0003, lParam: 0x7FFF_8000, id: 3, x: -32768, y: 32767},
		{name: "maximum x and minimum y", wParam: 0x0000_0003, lParam: 0x8000_7FFF, id: 3, x: 32767, y: -32768},
		{name: "minus one on both axes", wParam: 0x0000_0004, lParam: 0xFFFF_FFFF, id: 4, x: -1, y: -1},
		{name: "the ID is the low word, not the high one", wParam: 0x0005_0001, lParam: 0x0000_0000, id: 1, flags: 5},
		{name: "largest ID", wParam: 0x0000_FFFF, lParam: 0x0000_0000, id: 65535},
		{name: "largest ID and flags", wParam: 0xFFFF_FFFF, lParam: 0x0000_0000, id: 65535, flags: 65535},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, flags, x, y := decodePointer(tc.wParam, tc.lParam)
			if id != tc.id || flags != tc.flags || x != tc.x || y != tc.y {
				t.Errorf("decodePointer(%#x, %#x) = (%d, %d, %d, %d), want (%d, %d, %d, %d)",
					tc.wParam, tc.lParam, id, flags, x, y, tc.id, tc.flags, tc.x, tc.y)
			}
		})
	}
}

func TestTouchDecodePointerSignExtended(t *testing.T) {
	// On 64-bit Windows, lParam is a 64-bit value that holds the 32-bit message value,
	// sign-extended. Only the low 32 bits carry the position.
	for _, tc := range []struct {
		name string
		low  uint32
		x, y int16
	}{
		{name: "y is minus three", low: 0xFFFD_0005, x: 5, y: -3},
		{name: "x and y are minus two and minus one", low: 0xFFFF_FFFE, x: -2, y: -1},
	} {
		wide := int64(int32(tc.low))
		_, _, x, y := decodePointer(0, uintptr(wide))
		if x != tc.x || y != tc.y {
			t.Errorf("%s: decodePointer of the sign-extended %#x = (%d, %d), want (%d, %d)", tc.name, tc.low, x, y, tc.x, tc.y)
		}
	}
}

func TestTouchState(t *testing.T) {
	t.Run("down, move, up", func(t *testing.T) {
		var s touchState
		if got := s.down(1, 10, 20); !got {
			t.Errorf("down of a new touch = %v, want true", got)
		}
		if got := s.move(1, 11, 21); !got {
			t.Errorf("move of a touch to a new position = %v, want true", got)
		}
		if got := s.move(1, 11, 21); got {
			t.Errorf("move to the same position = %v, want false", got)
		}
		if x, y, ok := s.up(1); x != 11 || y != 21 || !ok {
			t.Errorf("up = (%v, %v, %v), want (11, 21, true)", x, y, ok)
		}
		if _, _, ok := s.up(1); ok {
			t.Error("up of a touch that already ended = true, want false")
		}
	})

	t.Run("second down updates the position and makes no event", func(t *testing.T) {
		var s touchState
		if got := s.down(1, 10, 20); !got {
			t.Errorf("first down = %v, want true", got)
		}
		if got := s.down(1, 30, 40); got {
			t.Errorf("second down = %v, want false", got)
		}
		if x, y, ok := s.up(1); x != 30 || y != 40 || !ok {
			t.Errorf("up = (%v, %v, %v), want (30, 40, true)", x, y, ok)
		}
	})

	t.Run("up without a down", func(t *testing.T) {
		var s touchState
		if x, y, ok := s.up(7); x != 0 || y != 0 || ok {
			t.Errorf("up = (%v, %v, %v), want (0, 0, false)", x, y, ok)
		}
	})

	t.Run("move without a down adds nothing", func(t *testing.T) {
		var s touchState
		if got := s.move(7, 1, 1); got {
			t.Errorf("move = %v, want false", got)
		}
		if _, _, ok := s.up(7); ok {
			t.Error("up after move without down = true, want false")
		}
	})

	t.Run("two touches interleaved", func(t *testing.T) {
		var s touchState
		s.down(1, 0, 0)
		s.down(2, 100, 100)
		if got := s.move(2, 101, 100); !got {
			t.Errorf("move of touch 2 = %v, want true", got)
		}
		if got := s.move(1, 1, 0); !got {
			t.Errorf("move of touch 1 = %v, want true", got)
		}
		if x, y, ok := s.up(2); x != 101 || y != 100 || !ok {
			t.Errorf("up of touch 2 = (%v, %v, %v), want (101, 100, true)", x, y, ok)
		}
		if x, y, ok := s.up(1); x != 1 || y != 0 || !ok {
			t.Errorf("up of touch 1 = (%v, %v, %v), want (1, 0, true)", x, y, ok)
		}
	})

	t.Run("cancelAll ends the touches in ID order with their last positions", func(t *testing.T) {
		var s touchState
		s.down(5, 50, 50)
		s.down(2, 20, 20)
		s.down(9, 90, 90)
		s.down(1, 10, 10)
		s.move(2, 21, 22)
		got := s.cancelAll()
		want := []touchEnd{{id: 1, x: 10, y: 10}, {id: 2, x: 21, y: 22}, {id: 5, x: 50, y: 50}, {id: 9, x: 90, y: 90}}
		if len(got) != len(want) {
			t.Fatalf("cancelAll returned %d touches, want %d: %v", len(got), len(want), got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("cancelAll[%d] = %+v, want %+v", i, got[i], want[i])
			}
		}
		if rest := s.cancelAll(); len(rest) != 0 {
			t.Errorf("second cancelAll returned %v, want none", rest)
		}
		if _, _, ok := s.up(5); ok {
			t.Error("up after cancelAll = true, want false")
		}
	})

	t.Run("64 touches fill the state and a 65th is ignored", func(t *testing.T) {
		var s touchState
		for i := range 64 {
			if got := s.down(i, float64(i), 0); !got {
				t.Fatalf("down of touch %d = %v, want true", i, got)
			}
		}
		if got := s.down(64, 64, 0); got {
			t.Errorf("65th touch = %v, want false", got)
		}
		if got := s.down(0, 9, 9); got {
			t.Errorf("down of a touch that is down, with the state full = %v, want false", got)
		}
		if x, y, ok := s.up(64); ok {
			t.Errorf("up of the ignored touch = (%v, %v, %v), want none", x, y, ok)
		}
		if x, y, ok := s.up(0); x != 9 || y != 9 || !ok {
			t.Errorf("up of touch 0 = (%v, %v, %v), want (9, 9, true)", x, y, ok)
		}
		if got := s.down(64, 64, 0); !got {
			t.Errorf("touch 64 after a touch ended = %v, want true", got)
		}
	})
}

func TestTouchCallback(t *testing.T) {
	w := new(Window)
	if _, err := w.SetTouchCallback(nil); !errors.Is(err, NotInitialized) {
		t.Errorf("SetTouchCallback before initialization: err = %v, want NotInitialized", err)
	}

	w.inputTouch(1, TouchBegan, 1, 2)

	var calls int
	var gotW *Window
	var gotID int
	var gotPhase TouchPhase
	var gotX, gotY float64
	w.callbacks.touch = func(cw *Window, id int, phase TouchPhase, x, y float64) {
		calls++
		gotW, gotID, gotPhase, gotX, gotY = cw, id, phase, x, y
	}
	w.inputTouch(3, TouchMoved, 12.5, -4)
	if calls != 1 || gotW != w || gotID != 3 || gotPhase != TouchMoved || gotX != 12.5 || gotY != -4 {
		t.Errorf("callback: %d calls on window %p, id %d, phase %v, at (%v, %v); want 1 call on window %p, id 3, TouchMoved, at (12.5, -4)",
			calls, gotW, gotID, gotPhase, gotX, gotY, w)
	}

	w.callbacks.touch = nil
	w.inputTouch(3, TouchEnded, 0, 0)
	if calls != 1 {
		t.Errorf("a nil callback was called: %d calls, want 1", calls)
	}
}

// pointerStep is one pointer message of a test sequence, with the touch phase that
// it must make and whether it must be consumed.
type pointerStep struct {
	name        string
	msg         pointerMessage
	id          int
	flags       uint16
	x, y        float64
	ptype       uint32
	typeErr     error
	hasCallback bool
	want        *touchEvent
	consumed    bool
}

func TestTouchMessages(t *testing.T) {
	// The pointer types and the contact flag are the Windows values: touch 2, pen 3, mouse 4,
	// and INCONTACT 0x0004.
	const (
		typeTouch = 2
		typePen   = 3
		typeMouse = 4
		inContact = 0x0004
	)
	event := func(id int, phase TouchPhase, x, y float64) *touchEvent {
		return &touchEvent{id: id, phase: phase, x: x, y: y}
	}
	// touch is a message from a touch, with a callback. It is consumed.
	touch := func(name string, msg pointerMessage, id int, flags uint16, x, y float64, want *touchEvent) pointerStep {
		return pointerStep{name: name, msg: msg, id: id, flags: flags, x: x, y: y, ptype: typeTouch, hasCallback: true, want: want, consumed: true}
	}
	// capture is a capture change of a pointer. It has no type test and no position.
	capture := func(name string, id int, want *touchEvent, consumed bool) pointerStep {
		return pointerStep{name: name, msg: pointerCaptureChanged, id: id, hasCallback: true, want: want, consumed: consumed}
	}
	gone := errors.New("GetPointerType failed")

	for _, tc := range []struct {
		name  string
		steps []pointerStep
	}{
		{name: "no callback leaves the message to the default procedure", steps: []pointerStep{
			{name: "down", msg: pointerDown, id: 1, x: 10, y: 20, ptype: typeTouch, hasCallback: false},
		}},
		{name: "a pen is not touch", steps: []pointerStep{
			{name: "down", msg: pointerDown, id: 1, x: 10, y: 20, ptype: typePen, hasCallback: true},
			{name: "up", msg: pointerUp, id: 1, x: 10, y: 20, ptype: typePen, hasCallback: true},
		}},
		{name: "a mouse is not touch", steps: []pointerStep{
			{name: "update in contact", msg: pointerUpdate, id: 1, flags: inContact, x: 10, y: 20, ptype: typeMouse, hasCallback: true},
		}},
		{name: "a failed pointer type call is not touch", steps: []pointerStep{
			{name: "down", msg: pointerDown, id: 1, x: 10, y: 20, ptype: typeTouch, typeErr: gone, hasCallback: true},
			{name: "update of the ID that was not taken", msg: pointerUpdate, id: 1, flags: inContact, x: 11, y: 21, ptype: typeTouch, hasCallback: true},
		}},
		{name: "down, move, up", steps: []pointerStep{
			touch("down", pointerDown, 1, 0, 10, 20, event(1, TouchBegan, 10, 20)),
			touch("update in contact", pointerUpdate, 1, inContact, 11, 21, event(1, TouchMoved, 11, 21)),
			touch("update to the same position", pointerUpdate, 1, inContact, 11, 21, nil),
			touch("up", pointerUp, 1, 0, 12, 22, event(1, TouchEnded, 12, 22)),
		}},
		{name: "second down updates the position without an event", steps: []pointerStep{
			touch("down", pointerDown, 1, 0, 10, 20, event(1, TouchBegan, 10, 20)),
			touch("second down", pointerDown, 1, 0, 30, 40, nil),
			touch("up", pointerUp, 1, 0, 30, 40, event(1, TouchEnded, 30, 40)),
		}},
		{name: "up without a down is not consumed", steps: []pointerStep{
			{name: "up", msg: pointerUp, id: 1, x: 5, y: 5, ptype: typeTouch, hasCallback: true},
		}},
		{name: "update without a down is not consumed", steps: []pointerStep{
			{name: "update in contact", msg: pointerUpdate, id: 1, flags: inContact, x: 5, y: 5, ptype: typeTouch, hasCallback: true},
		}},
		{name: "update and up skip the pointer type call", steps: []pointerStep{
			touch("down", pointerDown, 1, 0, 10, 20, event(1, TouchBegan, 10, 20)),
			{name: "update in contact with a failed type call", msg: pointerUpdate, id: 1, flags: inContact, x: 11, y: 21,
				typeErr: gone, hasCallback: true, want: event(1, TouchMoved, 11, 21), consumed: true},
			{name: "up with a failed type call", msg: pointerUp, id: 1, x: 12, y: 22,
				typeErr: gone, hasCallback: true, want: event(1, TouchEnded, 12, 22), consumed: true},
		}},
		{name: "hover update does not move the touch", steps: []pointerStep{
			touch("down", pointerDown, 1, 0, 10, 20, event(1, TouchBegan, 10, 20)),
			touch("hover update", pointerUpdate, 1, 0, 11, 21, nil),
			capture("capture change", 1, event(1, TouchEnded, 10, 20), true),
		}},
		{name: "capture change ends only its touch", steps: []pointerStep{
			touch("down 1", pointerDown, 1, 0, 10, 20, event(1, TouchBegan, 10, 20)),
			touch("down 2", pointerDown, 2, 0, 30, 40, event(2, TouchBegan, 30, 40)),
			capture("capture change of 1", 1, event(1, TouchEnded, 10, 20), true),
			touch("up 2", pointerUp, 2, 0, 31, 41, event(2, TouchEnded, 31, 41)),
		}},
		{name: "capture change of an unknown ID is not consumed", steps: []pointerStep{
			touch("down 2", pointerDown, 2, 0, 30, 40, event(2, TouchBegan, 30, 40)),
			capture("capture change of 7", 7, nil, false),
			touch("up 2", pointerUp, 2, 0, 30, 40, event(2, TouchEnded, 30, 40)),
		}},
		{name: "capture change skips the pointer type call", steps: []pointerStep{
			touch("down", pointerDown, 1, 0, 10, 20, event(1, TouchBegan, 10, 20)),
			{name: "capture change of a gone pointer", msg: pointerCaptureChanged, id: 1, typeErr: gone, hasCallback: true,
				want: event(1, TouchEnded, 10, 20), consumed: true},
		}},
		{name: "a reused ID is a new touch", steps: []pointerStep{
			touch("down", pointerDown, 1, 0, 10, 20, event(1, TouchBegan, 10, 20)),
			touch("up", pointerUp, 1, 0, 10, 20, event(1, TouchEnded, 10, 20)),
			touch("down again", pointerDown, 1, 0, 50, 60, event(1, TouchBegan, 50, 60)),
			touch("up again", pointerUp, 1, 0, 50, 60, event(1, TouchEnded, 50, 60)),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s touchState
			for _, st := range tc.steps {
				ev, reported, consumed := pointerTouch(&s, st.msg, st.id, st.flags, st.x, st.y, st.ptype, st.typeErr, st.hasCallback)
				if reported != (st.want != nil) || (reported && ev != *st.want) || consumed != st.consumed {
					t.Errorf("%s: got event %+v (reported %v), consumed %v; want %+v, consumed %v",
						st.name, ev, reported, consumed, st.want, st.consumed)
				}
			}
		})
	}
}

func TestTouchMessagesLimit(t *testing.T) {
	const inContact = 0x0004
	var s touchState
	for id := range 64 {
		ev, reported, consumed := pointerTouch(&s, pointerDown, id, 0, float64(id), 0, 2, nil, true)
		if want := (touchEvent{id: id, phase: TouchBegan, x: float64(id)}); !reported || !consumed || ev != want {
			t.Fatalf("down of touch %d: got %+v (reported %v, consumed %v), want %+v consumed", id, ev, reported, consumed, want)
		}
	}
	ev, reported, consumed := pointerTouch(&s, pointerDown, 64, 0, 64, 0, 2, nil, true)
	if reported || !consumed {
		t.Errorf("65th touch: got event %+v (reported %v), consumed %v; want no event, consumed", ev, reported, consumed)
	}
	// The 65th touch is not in the state, so its update is neither a move nor consumed.
	_, reported, consumed = pointerTouch(&s, pointerUpdate, 64, inContact, 65, 0, 2, nil, true)
	if reported || consumed {
		t.Errorf("update of the 65th touch: reported %v, consumed %v; want neither", reported, consumed)
	}
}

func TestTouchMessagesNoCallback(t *testing.T) {
	var s touchState
	s.down(1, 10, 20)
	ev, reported, consumed := pointerTouch(&s, pointerUp, 1, 0, 11, 21, 2, nil, false)
	if reported || consumed {
		t.Errorf("up without a callback: got event %+v (reported %v), consumed %v; want neither", ev, reported, consumed)
	}
	if x, y, ok := s.up(1); x != 10 || y != 20 || !ok {
		t.Errorf("the touch after an up without a callback = (%v, %v, %v), want (10, 20, true)", x, y, ok)
	}
}

// touchCall is one call of a touch callback.
type touchCall struct {
	who   string
	id    int
	phase TouchPhase
	x, y  float64
}

// recordTouches returns a touch callback that appends each call to calls, tagged with who.
func recordTouches(calls *[]touchCall, who string) TouchCallback {
	return func(_ *Window, id int, phase TouchPhase, x, y float64) {
		*calls = append(*calls, touchCall{who: who, id: id, phase: phase, x: x, y: y})
	}
}

func TestTouchSetCallback(t *testing.T) {
	_glfw.initialized = true
	defer func() { _glfw.initialized = false }()

	w := new(Window)
	var calls []touchCall
	if old, err := w.SetTouchCallback(recordTouches(&calls, "first")); err != nil || old != nil {
		t.Fatalf("first SetTouchCallback = (%v, %v), want (nil, nil)", old != nil, err)
	}
	old, err := w.SetTouchCallback(recordTouches(&calls, "second"))
	if err != nil || old == nil {
		t.Fatalf("second SetTouchCallback = (%v, %v), want the first callback and nil", old != nil, err)
	}
	old(w, 0, TouchBegan, 0, 0)
	if want := []touchCall{{who: "first", id: 0, phase: TouchBegan}}; !slices.Equal(calls, want) {
		t.Fatalf("the returned callback made %v, want %v", calls, want)
	}

	calls = nil
	w.touches.down(3, 30, 40)
	w.touches.down(1, 10, 20)
	if _, err := w.SetTouchCallback(nil); err != nil {
		t.Fatal(err)
	}
	want := []touchCall{
		{who: "second", id: 1, phase: TouchEnded, x: 10, y: 20},
		{who: "second", id: 3, phase: TouchEnded, x: 30, y: 40},
	}
	if !slices.Equal(calls, want) {
		t.Errorf("SetTouchCallback(nil) made %v through the old callback, want %v", calls, want)
	}
	if w.callbacks.touch != nil {
		t.Error("the touch callback is not nil after SetTouchCallback(nil)")
	}
	if _, _, ok := w.touches.up(1); ok {
		t.Error("a touch is still down after SetTouchCallback(nil)")
	}

	calls = nil
	if _, err := w.SetTouchCallback(recordTouches(&calls, "third")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SetTouchCallback(nil); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Errorf("SetTouchCallback(nil) with no touch down made %v, want no calls", calls)
	}
}

// TestTouchEndTouches is the last test of the file: the test-first run leaves it out
// while endTouches does not exist yet.
func TestTouchEndTouches(t *testing.T) {
	w := new(Window)
	var calls []touchCall
	w.callbacks.touch = recordTouches(&calls, "")
	w.touches.down(5, 50, 50)
	w.touches.down(2, 20, 20)
	w.touches.down(9, 90, 90)
	w.touches.down(1, 10, 10)
	w.touches.move(2, 21, 22)
	w.endTouches()
	want := []touchCall{
		{id: 1, phase: TouchEnded, x: 10, y: 10},
		{id: 2, phase: TouchEnded, x: 21, y: 22},
		{id: 5, phase: TouchEnded, x: 50, y: 50},
		{id: 9, phase: TouchEnded, x: 90, y: 90},
	}
	if !slices.Equal(calls, want) {
		t.Errorf("endTouches made %v, want %v", calls, want)
	}
	if _, _, ok := w.touches.up(5); ok {
		t.Error("a touch is still down after endTouches")
	}
	calls = nil
	w.endTouches()
	if len(calls) != 0 {
		t.Errorf("endTouches with no touch down made %v, want no calls", calls)
	}
}
