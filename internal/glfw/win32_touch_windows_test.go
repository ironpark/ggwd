// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The ggfx Authors

package glfw

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// touchInjectionEnv enables the touch injection tests. The tests send touch input to
// the desktop, so they run only when it is set to 1.
const touchInjectionEnv = "GGWD_TOUCH_INJECTION"

// touchInfoSize is the size of POINTER_TOUCH_INFO on 64-bit Windows.
const touchInfoSize = 144

// Flags of POINTER_INFO.pointerFlags, from the Windows SDK.
const (
	pointerFlagInRange   = 0x2     // POINTER_FLAG_INRANGE
	pointerFlagInContact = 0x4     // POINTER_FLAG_INCONTACT
	pointerFlagDown      = 0x10000 // POINTER_FLAG_DOWN
	pointerFlagUpdate    = 0x20000 // POINTER_FLAG_UPDATE
	pointerFlagUp        = 0x40000 // POINTER_FLAG_UP
)

// Flags of the steps of a touch: down and update are in range and in contact.
const (
	touchFlagsDown   = pointerFlagDown | pointerFlagInRange | pointerFlagInContact   // 0x10006
	touchFlagsUpdate = pointerFlagUpdate | pointerFlagInRange | pointerFlagInContact // 0x20006
	touchFlagsUp     = pointerFlagUp                                                 // 0x40000
)

// touchMaskAll marks the contact area, orientation, and pressure fields as valid.
// These are TOUCH_MASK_CONTACTAREA, TOUCH_MASK_ORIENTATION, and TOUCH_MASK_PRESSURE.
const touchMaskAll = 0x1 | 0x2 | 0x4

// fingerPath is the client path of each contact. Entry 0 is the down position.
// Entries 1 to 3 are the update positions, and the up is at entry 3.
var fingerPath = [2][4][2]int32{
	{{100, 100}, {110, 105}, {120, 110}, {130, 115}}, // the first finger moves right
	{{200, 100}, {190, 105}, {180, 110}, {170, 115}}, // the second finger moves left
}

// touchRecord is one call of the touch callback.
type touchRecord struct {
	id    int
	phase TouchPhase
	x, y  float64
}

// contact is one touch contact of a step. The position is in screen pixels.
type contact struct {
	flags uint32
	x, y  int32
}

// touchInfo returns a POINTER_TOUCH_INFO for a touch of pointer id with flags at the
// screen position (x, y). The contact rectangle is a 4 by 4 box around the position,
// because touchMaskAll marks it valid. The other fields that the test does not set stay zero.
func touchInfo(id uint32, flags uint32, x, y int32) [touchInfoSize]byte {
	var b [touchInfoSize]byte
	le := binary.LittleEndian
	le.PutUint32(b[0:], touchPointerType) // pointerType: PT_TOUCH
	le.PutUint32(b[4:], id)               // pointerId
	le.PutUint32(b[12:], flags)           // pointerFlags
	le.PutUint32(b[32:], uint32(x))       // ptPixelLocation.x
	le.PutUint32(b[36:], uint32(y))       // ptPixelLocation.y
	le.PutUint32(b[100:], touchMaskAll)   // touchMask
	le.PutUint32(b[104:], uint32(x-2))    // rcContact.left
	le.PutUint32(b[108:], uint32(y-2))    // rcContact.top
	le.PutUint32(b[112:], uint32(x+2))    // rcContact.right
	le.PutUint32(b[116:], uint32(y+2))    // rcContact.bottom
	le.PutUint32(b[136:], 90)             // orientation
	le.PutUint32(b[140:], 32000)          // pressure
	return b
}

// skipUnlessTouchInjection skips the test when the opt-in variable is not 1, and on a
// 32-bit system.
func skipUnlessTouchInjection(t *testing.T) {
	t.Helper()
	if os.Getenv(touchInjectionEnv) != "1" {
		t.Skipf("skipped: set %s=1 to inject touch input into a test window", touchInjectionEnv)
	}
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("skipped: POINTER_TOUCH_INFO is tested on 64-bit Windows only")
	}
}

// touchInjectionProcs loads the user32.dll procedures of the test. It skips the test
// when one of them is missing.
func touchInjectionProcs(t *testing.T) (initialize, inject, foreground *windows.LazyProc) {
	t.Helper()
	dll := windows.NewLazySystemDLL("user32.dll")
	initialize = dll.NewProc("InitializeTouchInjection")
	inject = dll.NewProc("InjectTouchInput")
	foreground = dll.NewProc("GetForegroundWindow")
	for _, p := range []*windows.LazyProc{initialize, inject, foreground} {
		if err := p.Find(); err != nil {
			t.Skipf("skipped: user32.dll has no %s: %v", p.Name, err)
		}
	}
	return initialize, inject, foreground
}

// startTouchWindow creates a 300 by 200 window and raises it. It waits until the window
// is the foreground window, and skips the test when that takes more than 5 seconds.
// The window is terminated when the test ends.
func startTouchWindow(t *testing.T, foreground *windows.LazyProc) *Window {
	t.Helper()
	if err := Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() {
		if err := Terminate(); err != nil {
			t.Errorf("Terminate: %v", err)
		}
	})
	if err := WindowHint(ClientAPI, NoAPI); err != nil {
		t.Fatal(err)
	}
	window, err := CreateWindow(300, 200, "touch", nil, nil)
	if err != nil {
		t.Fatalf("CreateWindow: %v", err)
	}
	focusErr := window.Focus()
	deadline := time.Now().Add(5 * time.Second)
	for !isForeground(foreground, window) {
		if time.Now().After(deadline) {
			t.Skipf("skipped: the test window is not the foreground window after 5 seconds (Focus: %v)", focusErr)
		}
		if err := PollEvents(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return window
}

// isForeground reports whether window is the foreground window.
func isForeground(foreground *windows.LazyProc, window *Window) bool {
	h, _, _ := foreground.Call()
	return windows.HWND(h) == window.platform.handle
}

// screenPoint converts a client position of window to screen pixels.
func screenPoint(t *testing.T, window *Window, x, y int32) (int32, int32) {
	t.Helper()
	pos := _POINT{x: x, y: y}
	if err := _ClientToScreen(window.platform.handle, &pos); err != nil {
		t.Fatalf("ClientToScreen(%d, %d): %v", x, y, err)
	}
	return pos.x, pos.y
}

// pumpEvents dispatches window messages for d. Windows cancels a contact that gets no
// update for about 100 ms, so the test pumps often.
func pumpEvents(t *testing.T, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		if err := PollEvents(); err != nil {
			t.Fatal(err)
		}
		if !time.Now().Before(deadline) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// touchInjector sends touch contacts to one test window.
type touchInjector struct {
	t          *testing.T
	window     *Window
	inject     *windows.LazyProc
	foreground *windows.LazyProc
	down       bool      // true while the contacts of the last step are down
	last       []contact // the contacts of the last step
}

// send injects one step for the contacts. Contact i gets pointer ID i, which must be
// below the maxCount of InitializeTouchInjection.
func (j *touchInjector) send(contacts []contact) error {
	buf := make([]byte, 0, len(contacts)*touchInfoSize)
	for i, c := range contacts {
		info := touchInfo(uint32(i), c.flags, c.x, c.y)
		buf = append(buf, info[:]...)
	}
	r, _, err := j.inject.Call(uintptr(len(contacts)), uintptr(unsafe.Pointer(&buf[0])))
	if int32(r) != 0 {
		return nil
	}
	if err == nil {
		return errors.New("InjectTouchInput returned FALSE")
	}
	return err
}

// coveredBy returns the first contact whose position is over another window, if any.
// Such a contact would reach that window instead of the test window.
func (j *touchInjector) coveredBy(contacts []contact) (contact, bool) {
	for _, c := range contacts {
		if _WindowFromPoint(_POINT{x: c.x, y: c.y}) != j.window.platform.handle {
			return c, true
		}
	}
	return contact{}, false
}

// step injects one step for the contacts and pumps events for 50 ms. The test skips,
// and injects nothing more, when the test window is not the foreground window or when
// another window covers a position.
func (j *touchInjector) step(contacts []contact) {
	j.t.Helper()
	if !isForeground(j.foreground, j.window) {
		j.t.Skip("skipped: the test window is not the foreground window, so no more input is injected")
	}
	if c, covered := j.coveredBy(contacts); covered {
		j.t.Skipf("skipped: another window covers the test position (screen %d, %d)", c.x, c.y)
	}
	if err := j.send(contacts); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			j.t.Skipf("skipped: InjectTouchInput is denied: %v", err)
		}
		j.t.Fatalf("InjectTouchInput of %+v: %v", contacts, err)
	}
	j.down = contacts[0].flags != touchFlagsUp
	j.last = contacts
	pumpEvents(j.t, 50*time.Millisecond)
}

// contactsAt returns the first n contacts at path entry k, with flags. It checks that
// each position is inside the client area of the test window.
func (j *touchInjector) contactsAt(n, k int, flags uint32) []contact {
	j.t.Helper()
	w, h, err := j.window.GetSize()
	if err != nil {
		j.t.Fatalf("GetSize: %v", err)
	}
	contacts := make([]contact, n)
	for f := range n {
		cx, cy := fingerPath[f][k][0], fingerPath[f][k][1]
		if cx < 0 || cy < 0 || int(cx) >= w || int(cy) >= h {
			j.t.Fatalf("position (%d, %d) is outside the %dx%d client area", cx, cy, w, h)
		}
		sx, sy := screenPoint(j.t, j.window, cx, cy)
		contacts[f] = contact{flags: flags, x: sx, y: sy}
	}
	return contacts
}

// injectPath injects the first n contacts of fingerPath: a down, three updates, and an
// up at the last position.
func (j *touchInjector) injectPath(n int) {
	j.t.Helper()
	for k := range 4 {
		flags := uint32(touchFlagsUpdate)
		if k == 0 {
			flags = touchFlagsDown
		}
		j.step(j.contactsAt(n, k, flags))
	}
	j.step(j.contactsAt(n, 3, touchFlagsUp))
}

// releaseHeld sends an up for each contact that is still down, at its last position.
// It sends nothing while the test window is not the foreground window, or when another
// window covers a position.
func (j *touchInjector) releaseHeld() {
	if !j.down {
		return
	}
	if !isForeground(j.foreground, j.window) {
		j.t.Logf("contacts are still down, and the test window is not the foreground window: no up is sent")
		return
	}
	contacts := make([]contact, len(j.last))
	for i, c := range j.last {
		contacts[i] = contact{flags: touchFlagsUp, x: c.x, y: c.y}
	}
	if c, covered := j.coveredBy(contacts); covered {
		j.t.Logf("contacts are still down, and another window covers (screen %d, %d): no up is sent", c.x, c.y)
		return
	}
	if err := j.send(contacts); err != nil {
		j.t.Errorf("sending the up of the contacts that are still down: %v", err)
	}
	j.down = false
}

// touchNear reports whether the client position (x, y) is within 2 pixels of p on each axis.
func touchNear(x, y float64, p [2]int32) bool {
	return math.Abs(x-float64(p[0])) <= 2 && math.Abs(y-float64(p[1])) <= 2
}

// checkTwoFingerTouches checks the touch callbacks of the two-finger sequence. Each touch
// must begin at a start position, move in the injected order, and end at the last one.
func checkTwoFingerTouches(t *testing.T, touches []touchRecord) {
	t.Helper()
	var ids []int
	byID := make(map[int][]touchRecord)
	for _, r := range touches {
		if _, seen := byID[r.id]; !seen {
			ids = append(ids, r.id)
		}
		byID[r.id] = append(byID[r.id], r)
	}
	if len(ids) != 2 {
		t.Fatalf("touch IDs = %v, want 2 IDs; callbacks: %+v", ids, touches)
	}

	matched := make(map[int]bool) // matched[f] is true when a touch began at the start of finger f
	for _, id := range ids {
		recs := byID[id]
		first, last := recs[0], recs[len(recs)-1]
		if first.phase != TouchBegan {
			t.Errorf("id %d: first phase = %v, want TouchBegan", id, first.phase)
		}
		if last.phase != TouchEnded {
			t.Errorf("id %d: last phase = %v, want TouchEnded", id, last.phase)
		}
		var began, moved, ended int
		for _, r := range recs {
			switch r.phase {
			case TouchBegan:
				began++
			case TouchMoved:
				moved++
			case TouchEnded:
				ended++
			}
		}
		if began != 1 || moved < 1 || ended != 1 {
			t.Errorf("id %d: %d began, %d moved, %d ended; want 1 began, at least 1 moved, 1 ended", id, began, moved, ended)
		}

		finger := -1
		for f := range 2 {
			if !matched[f] && touchNear(first.x, first.y, fingerPath[f][0]) {
				finger = f
			}
		}
		if finger < 0 {
			t.Errorf("id %d began at (%v, %v), which is no unmatched start position", id, first.x, first.y)
			continue
		}
		matched[finger] = true

		path := fingerPath[finger]
		next := 1 // path entry 0 is the down position
		for _, r := range recs {
			if r.phase != TouchMoved {
				continue
			}
			k := next
			for k < len(path) && !touchNear(r.x, r.y, path[k]) {
				k++
			}
			if k == len(path) {
				t.Errorf("id %d moved to (%v, %v), which is not a later injected position of finger %d", id, r.x, r.y, finger+1)
				break
			}
			next = k + 1
		}
		if !touchNear(last.x, last.y, path[len(path)-1]) {
			t.Errorf("id %d ended at (%v, %v), want the last injected position (%d, %d)", id, last.x, last.y, path[len(path)-1][0], path[len(path)-1][1])
		}
		if grows := last.x > first.x; grows != (finger == 0) {
			t.Errorf("id %d (finger %d): x went from %v to %v, want finger 1 to grow and finger 2 to fall", id, finger+1, first.x, last.x)
		}
	}
}

// TestTouchInjection injects two touch contacts into a test window. It checks the touch
// callbacks, and that Windows makes no mouse button events for the consumed touches.
func TestTouchInjection(t *testing.T) {
	skipUnlessTouchInjection(t)
	runtime.LockOSThread()
	initialize, inject, foreground := touchInjectionProcs(t)
	window := startTouchWindow(t, foreground)

	var touches []touchRecord
	if _, err := window.SetTouchCallback(func(_ *Window, id int, phase TouchPhase, x, y float64) {
		touches = append(touches, touchRecord{id: id, phase: phase, x: x, y: y})
	}); err != nil {
		t.Fatal(err)
	}
	var mouseButtons int
	if _, err := window.SetMouseButtonCallback(func(*Window, MouseButton, Action, ModifierKey) {
		mouseButtons++
	}); err != nil {
		t.Fatal(err)
	}
	if r, _, err := initialize.Call(2, 3); int32(r) == 0 {
		t.Skipf("skipped: InitializeTouchInjection failed: %v", err)
	}

	j := &touchInjector{t: t, window: window, inject: inject, foreground: foreground}
	// The cleanup runs before the Terminate cleanup, because cleanups run last in first out.
	t.Cleanup(j.releaseHeld)
	j.injectPath(2)

	if mouseButtons != 0 {
		t.Errorf("%d mouse button events came during the touch sequence, want 0", mouseButtons)
	}
	checkTwoFingerTouches(t, touches)
}
