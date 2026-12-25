// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2002-2006 Marcus Geelnard
// SPDX-FileCopyrightText: 2006-2019 Camilla Löwy <elmindreda@glfw.org>
// SPDX-FileCopyrightText: 2022 The Ebitengine Authors

package glfw

import (
	"image"
	"sync/atomic"

	"github.com/ebitengine/purego/objc"

	"github.com/ironpark/ggwd/internal/cocoa"
)

type platformWindowState struct {
	object    objc.ID // NSWindow
	delegate  objc.ID // GLFWWindowDelegate
	container objc.ID // GGWDContainerView (layer-backed NSWindow.contentView)
	view      objc.ID // GLFWContentView (top layer-hosting render view)
	layer     objc.ID // CALayer

	// passThrough holds an immutable slice of unoccluded native child view rects
	// (logical window coordinates, top-left origin) where GLFWContentView passes
	// hitTest:, mouseMoved:, and cursorUpdate: through to sibling child views.
	passThrough         atomic.Pointer[[]image.Rectangle]
	cursorInPassThrough bool

	maximized bool
	occluded  bool
	retina    bool

	width, height     int
	fbWidth, fbHeight int
	xscale, yscale    float64

	cursorWarpDeltaX, cursorWarpDeltaY float64

	markedText objc.ID // NSMutableAttributedString for IME composition

	// A window whose title bar is hidden: where its traffic lights go, nil for AppKit's place,
	// and the last press of the left button in it, for StartDrag. See cocoa_titlebar_darwin.go.
	titlebarHidden        bool
	trafficLights         *[2]float64
	defaultTrafficLights  bool
	defaultTitlebarHeight float64
	defaultButtonOrigins  [3]cocoa.NSPoint
	lastMouseDown         objc.ID
}

type platformMonitorState struct {
	displayID           uint32  // CGDirectDisplayID
	previousMode        uintptr // CGDisplayModeRef
	unitNumber          uint32
	screen              objc.ID // NSScreen
	fallbackRefreshRate float64
}

type platformCursorState struct {
	object objc.ID // NSCursor
}

type platformLibraryWindowState struct {
	eventSource  uintptr // CGEventSourceRef
	delegate     objc.ID
	cursorHidden bool
	inputSource  uintptr // TISInputSourceRef
	unicodeData  uintptr // CFDataRef
	helper       objc.ID
	keyUpMonitor objc.ID
	nibObjects   objc.ID

	keynames  [KeyLast + 1]string
	keycodes  [256]Key
	scancodes [KeyLast + 1]int

	clipboardString      string
	cascadePoint         [2]float64
	restoreCursorPosX    float64
	restoreCursorPosY    float64
	disabledCursorWindow *Window

	tis tisState
}

type tisState struct {
	kPropertyUnicodeKeyLayoutData        uintptr // CFStringRef
	kPropertyInputSourceType             uintptr // CFStringRef
	kPropertyInputSourceIsASCIICapable   uintptr // CFStringRef
	kTypeKeyboardInputMode               uintptr // CFStringRef
	kTypeKeyboardInputMethodWithoutModes uintptr // CFStringRef
	CopyCurrentKeyboardLayoutInputSource func() uintptr
	CopyCurrentKeyboardInputSource       func() uintptr
	GetInputSourceProperty               func(inputSource uintptr, propertyKey uintptr) uintptr
	GetKbdType                           func() uint8
	UCKeyTranslate                       func(keyLayoutPtr uintptr, virtualKeyCode uint16, keyAction uint16, modifierKeyState uint32, keyboardType uint32, keyTranslateOptions uint32, deadKeyState *uint32, maxStringLength int, actualStringLength *int, unicodeString *uint16) int32
}

type platformContextState struct {
	object      objc.ID // NSOpenGLContext
	pixelFormat objc.ID // NSOpenGLPixelFormat
}

type platformLibraryContextState struct{}
