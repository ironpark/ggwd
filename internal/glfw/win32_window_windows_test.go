// SPDX-License-Identifier: Apache-2.0

package glfw

import (
	"math"
	"runtime"
	"testing"
	"unsafe"
)

func TestDecodeDPIChangedWParam(t *testing.T) {
	tests := []struct {
		name       string
		xdpi, ydpi uint32
		wantX      float64
		wantY      float64
	}{
		{name: "100%", xdpi: 96, ydpi: 96, wantX: 1.0, wantY: 1.0},
		{name: "125%", xdpi: 120, ydpi: 120, wantX: 1.25, wantY: 1.25},
		{name: "150%", xdpi: 144, ydpi: 144, wantX: 1.5, wantY: 1.5},
		{name: "200%", xdpi: 192, ydpi: 192, wantX: 2.0, wantY: 2.0},
		{name: "160%, which a float32 cannot hold", xdpi: 154, ydpi: 154, wantX: 154.0 / 96, wantY: 154.0 / 96},
		{name: "asymmetric LOWORD=X HIWORD=Y", xdpi: 144, ydpi: 192, wantX: 1.5, wantY: 2.0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wParam := _WPARAM(tc.xdpi | (tc.ydpi << 16))
			gotXDPI, gotYDPI, gotX, gotY := decodeDPIChangedWParam(wParam)
			if gotXDPI != tc.xdpi || gotYDPI != tc.ydpi {
				t.Fatalf("dpi = (%d, %d); want (%d, %d)", gotXDPI, gotYDPI, tc.xdpi, tc.ydpi)
			}
			if gotX != tc.wantX || gotY != tc.wantY {
				t.Fatalf("scale = (%v, %v); want (%v, %v)", gotX, gotY, tc.wantX, tc.wantY)
			}
		})
	}
}

func TestDPIScaledWindowSize(t *testing.T) {
	tests := []struct {
		name                     string
		outerW, outerH           int32
		srcFrameW, srcFrameH     int32
		dstFrameW, dstFrameH     int32
		oldDPI, newDPI           uint32
		scaleToMonitor           bool
		wantOuterW, wantOuterH   int32
		wantClientW, wantClientH int32
	}{
		{
			name: "100% to 200% preserves logical DIP client size with non-linear frame",
			// 800x600 client + 16x39 frame at 96 DPI -> 1600x1200 client + 20x65 frame at 192 DPI
			outerW: 816, outerH: 639,
			srcFrameW: 16, srcFrameH: 39,
			dstFrameW: 20, dstFrameH: 65,
			oldDPI: 96, newDPI: 192,
			scaleToMonitor: true,
			wantOuterW:     1620, wantOuterH: 1265,
			wantClientW: 1600, wantClientH: 1200,
		},
		{
			name:   "200% to 100% round-trip preserves logical DIP client size",
			outerW: 1620, outerH: 1265,
			srcFrameW: 20, srcFrameH: 65,
			dstFrameW: 16, dstFrameH: 39,
			oldDPI: 192, newDPI: 96,
			scaleToMonitor: true,
			wantOuterW:     816, wantOuterH: 639,
			wantClientW: 800, wantClientH: 600,
		},
		{
			name:   "100% to 150% fractional scale rounds client size",
			outerW: 817, outerH: 640, // 801x601 client
			srcFrameW: 16, srcFrameH: 39,
			dstFrameW: 18, dstFrameH: 52,
			oldDPI: 96, newDPI: 144,
			scaleToMonitor: true,
			wantOuterW:     1220, wantOuterH: 954,
			wantClientW: 1202, wantClientH: 902,
		},
		{
			name:   "borderless window scales client size cleanly",
			outerW: 800, outerH: 600,
			srcFrameW: 0, srcFrameH: 0,
			dstFrameW: 0, dstFrameH: 0,
			oldDPI: 96, newDPI: 144,
			scaleToMonitor: true,
			wantOuterW:     1200, wantOuterH: 900,
			wantClientW: 1200, wantClientH: 900,
		},
		{
			name:   "scaleToMonitor false preserves physical client size",
			outerW: 816, outerH: 639,
			srcFrameW: 16, srcFrameH: 39,
			dstFrameW: 20, dstFrameH: 65,
			oldDPI: 96, newDPI: 192,
			scaleToMonitor: false,
			wantOuterW:     820, wantOuterH: 665,
			wantClientW: 800, wantClientH: 600,
		},
		{
			name:   "zero oldDPI falls back to frame delta only",
			outerW: 816, outerH: 639,
			srcFrameW: 16, srcFrameH: 39,
			dstFrameW: 20, dstFrameH: 65,
			oldDPI: 0, newDPI: 192,
			scaleToMonitor: true,
			wantOuterW:     820, wantOuterH: 665,
			wantClientW: 800, wantClientH: 600,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotW, gotH := dpiScaledWindowSize(
				tc.outerW, tc.outerH,
				tc.srcFrameW, tc.srcFrameH,
				tc.dstFrameW, tc.dstFrameH,
				tc.oldDPI, tc.newDPI,
				tc.scaleToMonitor,
			)
			if gotW != tc.wantOuterW || gotH != tc.wantOuterH {
				t.Fatalf("outer = (%d, %d); want (%d, %d)", gotW, gotH, tc.wantOuterW, tc.wantOuterH)
			}
			gotClientW, gotClientH := gotW-tc.dstFrameW, gotH-tc.dstFrameH
			if gotClientW != tc.wantClientW || gotClientH != tc.wantClientH {
				t.Fatalf("client = (%d, %d); want (%d, %d)", gotClientW, gotClientH, tc.wantClientW, tc.wantClientH)
			}
		})
	}
}

func TestScaleLimitForDPI(t *testing.T) {
	tests := []struct {
		name           string
		limit          int
		oldDPI, newDPI uint32
		want           int
	}{
		{name: "DontCare preserved", limit: DontCare, oldDPI: 96, newDPI: 192, want: DontCare},
		{name: "100% to 200%", limit: 400, oldDPI: 96, newDPI: 192, want: 800},
		{name: "200% to 100%", limit: 800, oldDPI: 192, newDPI: 96, want: 400},
		{name: "100% to 150%", limit: 301, oldDPI: 96, newDPI: 144, want: 452},
		{name: "same DPI", limit: 500, oldDPI: 144, newDPI: 144, want: 500},
		{name: "zero oldDPI", limit: 500, oldDPI: 0, newDPI: 144, want: 500},
		{name: "clamps to at least 1", limit: 1, oldDPI: 288, newDPI: 96, want: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := scaleLimitForDPI(tc.limit, tc.oldDPI, tc.newDPI); got != tc.want {
				t.Fatalf("scaleLimitForDPI(%d, %d, %d) = %d; want %d", tc.limit, tc.oldDPI, tc.newDPI, got, tc.want)
			}
		})
	}
}

func TestLogicalPageHeight(t *testing.T) {
	tests := []struct {
		name        string
		pixelHeight int
		scale       float64
		want        float64
	}{
		{name: "100%", pixelHeight: 800, scale: 1.0, want: 800},
		{name: "125%", pixelHeight: 1000, scale: 1.25, want: 800},
		{name: "150%", pixelHeight: 1200, scale: 1.5, want: 800},
		{name: "200%", pixelHeight: 1600, scale: 2.0, want: 800},
		{name: "zero scale falls back to pixel height", pixelHeight: 800, scale: 0, want: 800},
		{name: "negative scale falls back to pixel height", pixelHeight: 800, scale: -1.5, want: 800},
		{name: "NaN scale falls back to pixel height", pixelHeight: 800, scale: math.NaN(), want: 800},
		{name: "Inf scale falls back to pixel height", pixelHeight: 800, scale: math.Inf(1), want: 800},
		{name: "non-positive height returns 0", pixelHeight: 0, scale: 2.0, want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := logicalPageHeight(tc.pixelHeight, tc.scale)
			if got != tc.want {
				t.Fatalf("logicalPageHeight(%d, %v) = %v; want %v", tc.pixelHeight, tc.scale, got, tc.want)
			}
		})
	}

	// Verify WHEEL_PAGESCROLL produces the same logical scroll line at 200% DPI as at 100% DPI.
	lines1x, line1x, _ := wheelNotch(120, wheelPageScroll, logicalPageHeight(800, 1.0))
	lines2x, line2x, _ := wheelNotch(120, wheelPageScroll, logicalPageHeight(1600, 2.0))
	if lines1x != lines2x || line1x != line2x || line2x != 700 {
		t.Fatalf("WHEEL_PAGESCROLL mismatch: 1x=(%v, %v), 2x=(%v, %v); want line=700", lines1x, line1x, lines2x, line2x)
	}
}

func TestDiscardingIMESwallowsTeardownMessages(t *testing.T) {
	w := &Window{native: newNativeWindowState()}
	w.native.textEnabled = false
	w.native.discardingIME = true

	for _, msg := range []uint32{0x010d, 0x010e, 0x010f, 0x0286} {
		if _, handled := w.handleNativeMessage(msg, 0, 0x800); !handled {
			t.Fatalf("msg %#x was not swallowed during discardingIME teardown", msg)
		}
	}
}

func TestWin32QuitAndEndSessionEmitQuitBeforeClose(t *testing.T) {
	oldWindows := _glfw.windows
	oldQuit := _glfw.callbacks.quitRequest
	oldSent := _glfw.platformWindow.endSessionQuitSent
	defer func() {
		_glfw.windows = oldWindows
		_glfw.callbacks.quitRequest = oldQuit
		_glfw.platformWindow.endSessionQuitSent = oldSent
	}()

	var events []string
	w1 := &Window{}
	w2 := &Window{}
	w1.callbacks.close = func(*Window) { events = append(events, "close:1") }
	w2.callbacks.close = func(*Window) { events = append(events, "close:2") }
	_glfw.windows = []*Window{w1, w2}
	_glfw.callbacks.quitRequest = func() { events = append(events, "quit") }
	_glfw.platformWindow.endSessionQuitSent = false

	// 1. WM_QUIT helper emits QuitEvent strictly before every window's CloseEvent.
	requestWin32AppQuit()
	if len(events) != 3 || events[0] != "quit" || events[1] != "close:1" || events[2] != "close:2" {
		t.Fatalf("requestWin32AppQuit events = %v, want [quit close:1 close:2]", events)
	}

	// 2. WM_ENDSESSION(wParam=0) does nothing (cancelled shutdown).
	events = nil
	handleWin32EndSession(false)
	if len(events) != 0 {
		t.Fatalf("WM_ENDSESSION(false) emitted events = %v, want none", events)
	}

	// 3. WM_ENDSESSION(wParam=1) across multiple top-level windows emits QuitEvent + CloseEvents once.
	handleWin32EndSession(true)
	handleWin32EndSession(true)
	if len(events) != 3 || events[0] != "quit" || events[1] != "close:1" || events[2] != "close:2" {
		t.Fatalf("WM_ENDSESSION(true) x2 events = %v, want [quit close:1 close:2]", events)
	}

	// 4. Subsequent cancellation resets the deduplication flag.
	events = nil
	handleWin32EndSession(false)
	handleWin32EndSession(true)
	if len(events) != 3 || events[0] != "quit" {
		t.Fatalf("after reset WM_ENDSESSION(true) events = %v, want [quit close:1 close:2]", events)
	}
}

func TestWin32CharMessageConsumedAndResetGuards(t *testing.T) {
	cases := []struct {
		name string
		msg  uint32
		wp   uintptr
		want bool
	}{
		{"wm_char_ascii", _WM_CHAR, 'a', true},
		{"wm_char_space", _WM_CHAR, ' ', true},
		{"wm_char_hangul", _WM_CHAR, 0xD55C, true},
		{"wm_char_surrogate", _WM_CHAR, 0xD83D, true},
		{"wm_deadchar", _WM_DEADCHAR, '^', true},
		{"wm_char_enter", _WM_CHAR, '\r', false},
		{"wm_char_tab", _WM_CHAR, '\t', false},
		{"wm_char_backspace", _WM_CHAR, '\b', false},
		{"wm_char_escape", _WM_CHAR, 0x1B, false},
		{"wm_char_del", _WM_CHAR, 0x7F, false},
		{"wm_syschar", _WM_SYSCHAR, 'a', false},
		{"wm_keydown", _WM_KEYDOWN, 'A', false},
	}
	for _, tc := range cases {
		if got := isWin32CharMessageConsumed(tc.msg, tc.wp); got != tc.want {
			t.Errorf("%s: isWin32CharMessageConsumed(%#x, %#x) = %v, want %v", tc.name, tc.msg, tc.wp, got, tc.want)
		}
	}

	for _, tc := range []struct {
		name string
		mods ModifierKey
		want bool
	}{
		{"plain", 0, true},
		{"shift", ModShift, true},
		{"alt", ModAlt, true},
		{"ctrl", ModControl, false},
		{"altgr_ctrl_alt", ModControl | ModAlt, true},
		{"altgr_shift", ModControl | ModAlt | ModShift, true},
		{"win", ModSuper, false},
		{"ctrl_alt_win", ModControl | ModAlt | ModSuper, false},
	} {
		if got := win32CharPeekEligible(tc.mods); got != tc.want {
			t.Errorf("%s: win32CharPeekEligible(%v) = %v, want %v", tc.name, tc.mods, got, tc.want)
		}
	}

	w := &Window{native: newNativeWindowState()}
	w.SetTextInputOrdered(true)
	var comps []uint64
	var doneCount int
	w.SetCompositionCallback(func(text string, _, _, _, _ int, _ bool, done bool, _ string, seq uint64) {
		comps = append(comps, seq)
		if done && text == "" {
			doneCount++
		}
	})

	// discardingIME suppresses re-entrant WM_IME_* messages during CPS_CANCEL.
	w.native.discardingIME = true
	for _, msg := range []uint32{0x010d, 0x010e, 0x010f, 0x0286} {
		if _, handled := w.handleNativeMessage(msg, 0, 0); !handled {
			t.Fatalf("discardingIME failed to suppress %#x", msg)
		}
	}
	w.native.discardingIME = false

	w.inputComposition("ㅎ", 3, 3, false)
	w.inputComposition("하", 3, 3, false)
	if w.native.imeUserSeq != 2 {
		t.Fatalf("imeUserSeq = %d, want 2", w.native.imeUserSeq)
	}

	// Stale SetTextInputContextAt and ResetTextInput are ignored.
	w.SetTextInputContextAt("stale", "", 1)
	if w.native.before != "" {
		t.Fatalf("stale SetTextInputContextAt applied: %q", w.native.before)
	}
	w.ResetTextInput(1)
	if !w.native.composing || doneCount != 0 {
		t.Fatalf("stale ResetTextInput(1) cleared composing=%v doneCount=%d", w.native.composing, doneCount)
	}

	// Up-to-date ResetTextInput(2) emits Done without advancing imeUserSeq.
	w.ResetTextInput(2)
	if w.native.composing || doneCount != 1 {
		t.Fatalf("ResetTextInput(2): composing=%v doneCount=%d", w.native.composing, doneCount)
	}
	if w.native.imeUserSeq != 2 {
		t.Fatalf("imeUserSeq after reset = %d, want 2", w.native.imeUserSeq)
	}
	w.SetTextInputContextAt("ok", "end", 2)
	if w.native.before != "ok" || w.native.after != "end" {
		t.Fatalf("context after reset = (%q, %q)", w.native.before, w.native.after)
	}
}

func TestResizeHit(t *testing.T) {
	r := _RECT{left: -800, top: -100, right: -200, bottom: 300}
	for _, tc := range []struct {
		x, y int
		want uintptr
	}{
		{-800, -100, _HTTOPLEFT}, {-201, -100, _HTTOPRIGHT},
		{-799, 299, _HTBOTTOMLEFT}, {-201, 299, _HTBOTTOMRIGHT},
		{-790, 0, _HTLEFT}, {-212, 0, _HTRIGHT}, {-500, -90, _HTTOP},
		{-500, 288, _HTBOTTOM}, {-788, -88, _HTCLIENT},
	} {
		if got := resizeHit(r, tc.x, tc.y, 12); got != tc.want {
			t.Errorf("hit(%d,%d) = %d, want %d", tc.x, tc.y, got, tc.want)
		}
	}
}

func TestWin32CustomFrame(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	defer Terminate()
	for hint, v := range map[Hint]int{Visible: False, ClientAPI: NoAPI, Resizable: True, TitlebarHidden: True} {
		if err := WindowHint(hint, v); err != nil {
			t.Fatal(err)
		}
	}
	w, err := CreateWindow(480, 320, "frame test", nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	checkSize := func() {
		t.Helper()
		if x, y, err := w.GetSize(); err != nil || x != 480 || y != 320 {
			t.Fatalf("client size %dx%d, err %v", x, y, err)
		}
	}
	checkSize()
	w.SetTitlebarHidden(false)
	checkSize()
	w.SetTitlebarHidden(true)
	checkSize()
	if err := w.SetAttrib(Decorated, False); err != nil {
		t.Fatal(err)
	}
	checkSize()
	h := w.platform.handle
	r, err := _GetWindowRect(h)
	if err != nil {
		t.Fatal(err)
	}
	lp := _LPARAM(uint16(r.left+1)) | _LPARAM(uint16(r.top+1))<<16
	if hit := _SendMessageW(h, _WM_NCHITTEST, 0, lp); hit != _HTTOPLEFT {
		t.Fatalf("corner hit %d", hit)
	}
	for _, width := range []int{600, DontCare} {
		if err := w.SetSizeLimits(250, DontCare, width, DontCare); err != nil {
			t.Fatal(err)
		}
		var m _MINMAXINFO
		m.ptMinTrackSize.y, m.ptMaxTrackSize.y = 17, 999
		_SendMessageW(h, _WM_GETMINMAXINFO, 0, _LPARAM(uintptr(unsafe.Pointer(&m))))
		if m.ptMinTrackSize.x != 250 || m.ptMinTrackSize.y != 17 || m.ptMaxTrackSize.y != 999 || (width != DontCare && m.ptMaxTrackSize.x != 600) {
			t.Fatalf("tracking limits %+v", m)
		}
		style, err := _GetWindowLongW(h, _GWL_STYLE)
		if err != nil || (uint32(style)&_WS_MAXIMIZEBOX != 0) != (width == DontCare) {
			t.Fatalf("width %d, style %#x, err %v", width, style, err)
		}
	}

	if err := w.SetSizeLimits(DontCare, 150, DontCare, 450); err != nil {
		t.Fatal(err)
	}
	var limits _MINMAXINFO
	_SendMessageW(h, _WM_GETMINMAXINFO, 0, _LPARAM(uintptr(unsafe.Pointer(&limits))))
	if limits.ptMinTrackSize.y != 150 || limits.ptMaxTrackSize.y != 450 {
		t.Fatalf("height limits %+v", limits)
	}
	w.TitlebarDoubleClick()
	if _IsZoomed(h) {
		t.Fatal("maximized despite height limit")
	}

	if err := w.SetSizeLimits(DontCare, DontCare, DontCare, DontCare); err != nil {
		t.Fatal(err)
	}
	if err := w.Show(); err != nil {
		t.Fatal(err)
	}
	w.TitlebarDoubleClick()
	if !_IsZoomed(h) {
		t.Fatal("double click did not maximize")
	}
	w.TitlebarDoubleClick()
	if _IsZoomed(h) {
		t.Fatal("double click did not restore")
	}
	checkSize()

	child, err := CreateWindowWithOptions(320, 240, "tool", nil, nil, Win32Options{Owner: w, SkipTaskbar: true, NoActivate: true, DisableMaximize: true, DisableMinimize: true})
	if err != nil {
		t.Fatal(err)
	}
	defer child.Destroy()
	ch := child.platform.handle
	style, err := _GetWindowLongW(ch, _GWL_STYLE)
	if err != nil || style&(_WS_MINIMIZEBOX|_WS_MAXIMIZEBOX) != 0 || style&_WS_THICKFRAME == 0 {
		t.Fatalf("tool style %#x, err %v", style, err)
	}
	ex, err := _GetWindowLongW(ch, _GWL_EXSTYLE)
	if err != nil || ex&_WS_EX_TOOLWINDOW == 0 || ex&_WS_EX_NOACTIVATE == 0 || ex&_WS_EX_APPWINDOW != 0 {
		t.Fatalf("tool ex style %#x, err %v", ex, err)
	}
	if got := _SendMessageW(ch, _WM_MOUSEACTIVATE, 0, 0); got != _MA_NOACTIVATE {
		t.Fatalf("mouse activation %d", got)
	}
	if err := child.SetOpacity(0.75); err != nil {
		t.Fatal(err)
	}
	if alpha, err := child.GetOpacity(); err != nil || math.Abs(float64(alpha)-0.75) > 0.01 {
		t.Fatalf("opacity %f, err %v", alpha, err)
	}
	if err := w.Destroy(); err != nil {
		t.Fatal(err)
	}
	if _, err := _GetWindowRect(ch); err != nil || child.win32.Owner != nil {
		t.Fatalf("child did not survive owner close: %v", err)
	}
}
