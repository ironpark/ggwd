// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The ggfx Authors

//go:build darwin || freebsd || linux || netbsd || windows

package glfw

import (
	"maps"
	"slices"
)

// TouchPhase is what happened to a touch.
type TouchPhase int

const (
	TouchBegan TouchPhase = iota
	TouchMoved
	// TouchEnded ends a touch. Known limit: a touch that the system cancels is reported as
	// ended too, because POINTER_MESSAGE_FLAG_CANCELED is not read.
	TouchEnded
)

// TouchCallback reports a touch phase. id identifies the touch until it ends.
// x and y are its position in client pixels.
type TouchCallback func(w *Window, id int, phase TouchPhase, x, y float64)

// touchPointerType is the pointer type of a touch in a pointer message (PT_TOUCH).
const touchPointerType = 2

// pointerInContact is the flag of a pointer message while the pointer touches the
// surface (POINTER_MESSAGE_FLAG_INCONTACT). The flags are the high word of wParam.
const pointerInContact = 0x0004

// maxTouches is the number of touches that are down at once. A further touch is ignored.
const maxTouches = 64

// touchPoint is a touch that is down, with its last position.
type touchPoint struct {
	x, y float64
}

// touchState holds the touches that are down. Its zero value is ready to use.
type touchState struct {
	points map[int]touchPoint
}

// touchEnd is a touch that ends, with its last position.
type touchEnd struct {
	id   int
	x, y float64
}

// down starts a touch and reports whether it is new. A second down of the same
// ID updates the position of the touch and reports false.
func (s *touchState) down(id int, x, y float64) bool {
	if _, ok := s.points[id]; ok {
		s.points[id] = touchPoint{x, y}
		return false
	}
	if len(s.points) >= maxTouches {
		return false
	}
	if s.points == nil {
		s.points = make(map[int]touchPoint)
	}
	s.points[id] = touchPoint{x, y}
	return true
}

// move updates the position of a touch. It reports true when the touch is down
// and the position changed.
func (s *touchState) move(id int, x, y float64) bool {
	p, ok := s.points[id]
	if !ok || p == (touchPoint{x, y}) {
		return false
	}
	s.points[id] = touchPoint{x, y}
	return true
}

// up ends a touch and returns its last position. It reports false when the touch
// is not down.
func (s *touchState) up(id int) (x, y float64, ok bool) {
	p, ok := s.points[id]
	if !ok {
		return 0, 0, false
	}
	delete(s.points, id)
	return p.x, p.y, true
}

// position returns the last position of a touch. It reports false when the touch
// is not down.
func (s *touchState) position(id int) (x, y float64, ok bool) {
	p, ok := s.points[id]
	return p.x, p.y, ok
}

// cancelAll removes every touch that is down. It returns them in ascending ID
// order, with their last positions.
func (s *touchState) cancelAll() []touchEnd {
	ids := slices.Sorted(maps.Keys(s.points))
	ends := make([]touchEnd, 0, len(ids))
	for _, id := range ids {
		p := s.points[id]
		ends = append(ends, touchEnd{id: id, x: p.x, y: p.y})
	}
	clear(s.points)
	return ends
}

// decodePointer splits the parameters of a pointer message. The pointer ID is the
// low word of wParam, and the flags are the high word. The position is the low and
// high word of lParam as signed screen coordinates. A capture change has no position.
func decodePointer(wParam, lParam uintptr) (id uint16, flags uint16, x, y int16) {
	return uint16(wParam), uint16(wParam >> 16), int16(uint16(lParam)), int16(uint16(lParam >> 16))
}

// pointerMessage is a pointer message that the touch state handles.
type pointerMessage int

const (
	pointerDown pointerMessage = iota
	pointerUpdate
	pointerUp
	pointerCaptureChanged
)

// touchEvent is a touch phase that a pointer message makes.
type touchEvent struct {
	id    int
	phase TouchPhase
	x, y  float64
}

// isTouchPointer reports whether a down message is from a touch: the pointer type
// call succeeded, and the type is touch.
func isTouchPointer(ptype uint32, typeErr error) bool {
	return typeErr == nil && ptype == touchPointerType
}

// pointerTouch applies a pointer message to the touch state. It returns the touch
// phase that the message makes, if any, and whether the message is consumed. A
// consumed message must not reach the default procedure, because the default
// procedure makes mouse messages from a touch. ptype and typeErr are the result of
// the pointer type call, which only a down makes. Any other message must name a touch
// that is in the state; a pointer that is not in the state is left to the default
// procedure. A capture change has no position, so its touch ends at the last one.
func pointerTouch(s *touchState, msg pointerMessage, id int, flags uint16, x, y float64, ptype uint32, typeErr error, hasCallback bool) (ev touchEvent, reported, consumed bool) {
	if !hasCallback {
		return touchEvent{}, false, false
	}
	if msg == pointerDown {
		if !isTouchPointer(ptype, typeErr) {
			return touchEvent{}, false, false
		}
		if s.down(id, x, y) {
			return touchEvent{id: id, phase: TouchBegan, x: x, y: y}, true, true
		}
		// A down of a touch that is already down, or past maxTouches, makes no event.
		return touchEvent{}, false, true
	}
	if _, _, ok := s.position(id); !ok {
		return touchEvent{}, false, false
	}
	switch msg {
	case pointerUpdate:
		// A pointer that hovers, without contact, does not move the touch.
		if flags&pointerInContact != 0 && s.move(id, x, y) {
			return touchEvent{id: id, phase: TouchMoved, x: x, y: y}, true, true
		}
		return touchEvent{}, false, true
	case pointerUp:
		// The up message carries the position where the touch lifted.
		s.move(id, x, y)
	}
	ex, ey, _ := s.up(id)
	return touchEvent{id: id, phase: TouchEnded, x: ex, y: ey}, true, true
}
