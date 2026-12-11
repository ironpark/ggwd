// Copyright 2026 The ggfx Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package ggwd

import (
	"image"
	"io/fs"

	"github.com/ironpark/ggfx"
	"github.com/ironpark/ggfx/host"
	"github.com/ironpark/ggwd/internal/ui"
)

// Event is what a Handler receives. Every event but StartEvent, WakeEvent, SystemColorModeEvent,
// MonitorEvent, QuitEvent and ReopenEvent belongs to a Window.
//
// Positions and sizes are in device-independent pixels (DIP), and the positions in input events
// are relative to the window's client area.
type Event interface {
	isEvent()
}

// StartEvent is the first event. The handler creates its windows here.
type StartEvent struct{}

// WakeEvent is delivered once for every call to [Wake]. It is for no window, and arrives
// whether or not any window draws.
type WakeEvent struct{}

// BackgroundFrameEvent is a frame of the renderer that belongs to no window, which
// [RequestBackgroundFrame] asks for: images can be drawn to and read back in it, as in a
// [FrameEvent], and nothing is presented. It arrives whether or not any window is shown.
type BackgroundFrameEvent struct{}

// SystemColorModeEvent reports that the system's color mode, which [SystemColorMode] returns,
// changed. It is for no window. The change is noticed within a second.
type SystemColorModeEvent struct {
	Mode ColorMode
}

// MonitorEvent reports that a monitor was connected or disconnected, or changed its resolution,
// scale or arrangement. It is for no window; [AppendMonitors] lists the monitors there are now. A
// window whose monitor changed also gets a ResizeEvent when its scale changed. The browser does
// not report it.
type MonitorEvent struct{}

// QuitEvent reports that the user or OS asked the app to quit, as with Command-Q or the Dock's
// Quit on macOS, or WM_QUIT / WM_ENDSESSION on Windows. Every window's CloseEvent follows it, so
// a handler tells a quit from a window's close button by it. It is for no window.
type QuitEvent struct{}

// ReopenEvent reports that the user opened the running app again, as by clicking its Dock icon:
// the way back to a window the app hid. It is for no window, and only macOS reports it.
type ReopenEvent struct{}

// FrameEvent asks the handler to draw Screen. Screen is in physical pixels; Scale converts
// device-independent pixels to physical pixels. Screen is valid during the event only.
//
// Kept reports that Screen holds what the last frame presented, and only what changed since
// needs drawing over it; else it is cleared, for a frame drawn whole. Only a graphics driver that
// can keep a frame, as Metal does, reports it.
// SetDamage, called while the frame is drawn, gives the parts of it in physical pixels that differ
// from the frame before, for the present to show those alone; not called, all of it shows.
// SetLoops, non-nil only when the surface supports compositor-driven native loops (macOS Metal
// swap chain), updates the native loop sublayers atomically with this frame's presentation.
type FrameEvent struct {
	Window    *Window
	Screen    *ggfx.Image
	Scale     float64
	Kept      bool
	SetDamage func(rects []image.Rectangle)
	SetLoops  func(loops []host.NativeLoop) bool
}

// ResizeEvent reports that the client area size or the scale changed. A window gets one right
// after it is created.
type ResizeEvent struct {
	Window *Window
	Width  float64
	Height float64
	Scale  float64
}

// MoveEvent reports that the window moved, whoever moved it. X and Y are its position on its
// monitor, as [Window.Position] returns it. A window gets one right after it is created. The
// browser does not report it.
type MoveEvent struct {
	Window *Window
	X      float64
	Y      float64
}

// FocusEvent reports that the window gained or lost the keyboard focus.
type FocusEvent struct {
	Window  *Window
	Focused bool
}

// WindowState is whether a window is minimized, maximized or fullscreen. A window that is two of
// them, such as a minimized maximized window, is the first of fullscreen, minimized and
// maximized.
type WindowState int

const (
	WindowStateNormal     WindowState = WindowState(ui.WindowStateNormal)
	WindowStateMinimized  WindowState = WindowState(ui.WindowStateMinimized)
	WindowStateMaximized  WindowState = WindowState(ui.WindowStateMaximized)
	WindowStateFullscreen WindowState = WindowState(ui.WindowStateFullscreen)
)

// WindowStateEvent reports that the window was minimized, maximized, made fullscreen or restored,
// whether the app, the user or the platform did it. A window that starts in a state other than
// WindowStateNormal reports it after its first ResizeEvent. The browser reports fullscreen alone.
type WindowStateEvent struct {
	Window *Window
	State  WindowState
}

// CloseEvent reports that the user asked to close the window. The window closes after the event
// is handled unless KeepOpen is called.
type CloseEvent struct {
	Window   *Window
	keepOpen func()
}

// KeepOpen keeps the window open.
func (c CloseEvent) KeepOpen() {
	c.keepOpen()
}

// ClosedEvent reports that the window closed, after a CloseEvent that did not keep it open or a
// [Window.Close]. It is the window's last event: its methods do nothing from now on. [Run] ends
// when no window is open after it is handled.
type ClosedEvent struct {
	Window *Window
}

// KeyEvent reports a key press or release. Repeat is set for the presses the OS generates while
// the key is held. ConsumedByIME is set when ordered text input is enabled (see
// [Window.SetTextInputOrdered]) and the native IME consumed the key press. IMEInputSource is
// stamped on the main thread when a non-ASCII-capable keyboard input mode (such as Korean,
// Japanese Hiragana or Chinese Pinyin on macOS) is active at the time of the key event.
type KeyEvent struct {
	Window         *Window
	Key            Key
	Pressed        bool
	Repeat         bool
	Modifiers      Mods
	ConsumedByIME  bool
	IMEInputSource bool
}

// TextEvent carries the characters the user typed.
type TextEvent struct {
	Window *Window
	Text   string
	// Replacement is the text that Text replaces, when a native IME replaces surrounding text
	// (for example the macOS accent menu), and nil otherwise.
	Replacement *TextRange
	// ReplacedText is the substring extracted from the main thread's surrounding-text context
	// that Replacement covered when this event was generated, or empty when Replacement is nil.
	ReplacedText string
	// Passthrough reports that the IME committed the text and also passed
	// the key that typed it on, as a KeyEvent, rather than consuming it:
	// the macOS Korean IME commits the syllable it holds as Enter is
	// pressed, and Enter is still for the app.
	Passthrough bool
	// Seq is the monotonically increasing main-thread IME event sequence number.
	Seq uint64
}

// TextRange is a range of text around the caret, in UTF-8 byte offsets relative to the caret in
// the context given to [Window.SetTextInputContext]: Start is negative before the caret.
type TextRange struct {
	Start, End int
}

// CompositionEvent reports IME marked text on macOS, Windows, X11 and Wayland. Start and End
// are UTF-8 byte offsets within Text. Done ends the composition and Text is empty;
// committed characters arrive separately as TextEvent.
type CompositionEvent struct {
	Window     *Window
	Text       string
	Start, End int
	// Replacement is the surrounding text around the caret that this composition replaces
	// (for example reconversion or setMarkedText with a replacementRange), and nil otherwise.
	Replacement *TextRange
	// ReplacedText is the substring extracted from the main thread's surrounding-text context
	// that Replacement covered when this event was generated, or empty when Replacement is nil.
	ReplacedText string
	Done         bool
	// Seq is the monotonically increasing main-thread IME event sequence number.
	Seq uint64
}

// DragPhase identifies a stage of a file drag before or after the drop.
type DragPhase int

const (
	DragEntered DragPhase = iota
	DragMoved
	DragExited
	DragEnded
)

// DragEvent reports a native file drag on macOS and Windows. Files is nil when the platform
// cannot provide the paths. DropEvent delivers the files when the user drops them.
type DragEvent struct {
	Window *Window
	Phase  DragPhase
	X, Y   float64
	Files  fs.FS
}

// MouseMoveEvent reports the cursor position. Modifiers are the modifier keys held as the
// cursor moved.
type MouseMoveEvent struct {
	Window    *Window
	X         float64
	Y         float64
	Modifiers Mods
}

// MouseEnterEvent reports that the cursor entered the client area, or left it when Entered is
// false. A MouseMoveEvent follows an entry.
type MouseEnterEvent struct {
	Window  *Window
	Entered bool
}

// MouseButtonEvent reports a button press or release at the cursor position. Modifiers are the
// modifier keys held at the press, including one pressed while another window had the focus.
type MouseButtonEvent struct {
	Window    *Window
	Button    MouseButton
	Pressed   bool
	X         float64
	Y         float64
	Modifiers Mods
}

// ScrollEvent reports a wheel or trackpad scroll. X and Y count it in lines, and Line is how far
// a line moves a scrolling view, in points: the view moves X*Line across and Y*Line down, which is
// what the platform and its settings scroll for the same input. A wheel with notches reports
// them, one a line, so that what steps by the notch, a zoom or a pager, can count them: Line is
// then what the system scrolls a notch (100 on Windows as it ships, and as the user set it; 53
// under X; a browser's own distance), and on macOS, where the system speeds a wheel up by itself,
// 40 for each of the lines it reports. Modifiers are the modifier keys held as the scroll happened.
type ScrollEvent struct {
	Window *Window
	X      float64
	Y      float64
	// Line is the points a line of X and Y moves a scrolling view by. It
	// is PreciseLine for a precise scroll.
	Line      float64
	Modifiers Mods
	// Phase is where the scroll is in the trackpad gesture making it, on
	// a platform that says (macOS): ScrollPhaseEnded is the fingers
	// lifting, which moves nothing. A wheel's scrolls have ScrollPhaseNone.
	Phase ScrollPhase
	// Precise is set for a scroll from a device that scrolls by points, as
	// a trackpad does, rather than by notches: X and Y are its points over
	// PreciseLine, so it moves X*PreciseLine points on screen. Such a
	// device moves the view itself, the system adding the momentum after
	// the fingers lift, and its scrolls are to be followed as they come; a
	// scroll that is not precise is a step, which a view may ease over.
	// Beside a trackpad on macOS, a precision touchpad's and a free-spinning
	// wheel's scrolls on Windows are precise, and in a browser every scroll
	// in pixels that is not whole notches of a wheel.
	Precise bool
}

// PreciseLine is the points of a precise scroll that make the line a
// ScrollEvent counts it in, as GLFW counts a trackpad's.
const PreciseLine = 10

// ScrollPhase is where a scroll is in the trackpad gesture that makes it.
type ScrollPhase int

const (
	ScrollPhaseNone          ScrollPhase = ScrollPhase(ui.ScrollPhaseNone)          // a wheel, or no gesture reported
	ScrollPhaseBegan         ScrollPhase = ScrollPhase(ui.ScrollPhaseBegan)         // the fingers start to move
	ScrollPhaseChanged       ScrollPhase = ScrollPhase(ui.ScrollPhaseChanged)       // the fingers move on
	ScrollPhaseEnded         ScrollPhase = ScrollPhase(ui.ScrollPhaseEnded)         // the fingers lift
	ScrollPhaseMomentum      ScrollPhase = ScrollPhase(ui.ScrollPhaseMomentum)      // momentum after they lift
	ScrollPhaseMomentumEnded ScrollPhase = ScrollPhase(ui.ScrollPhaseMomentumEnded) // the momentum stops
)

// TouchPhase is what happened to a touch.
type TouchPhase int

const (
	TouchPhaseBegan TouchPhase = TouchPhase(ui.TouchPhaseBegan)
	TouchPhaseMoved TouchPhase = TouchPhase(ui.TouchPhaseMoved)
	TouchPhaseEnded TouchPhase = TouchPhase(ui.TouchPhaseEnded)
)

// TouchEvent reports a touch.
type TouchEvent struct {
	Window *Window
	ID     TouchID
	Phase  TouchPhase
	X      float64
	Y      float64
}

// DropEvent reports files dropped on the window.
type DropEvent struct {
	Window *Window
	Files  fs.FS
}

func (StartEvent) isEvent()           {}
func (WakeEvent) isEvent()            {}
func (BackgroundFrameEvent) isEvent() {}
func (SystemColorModeEvent) isEvent() {}
func (MonitorEvent) isEvent()         {}
func (QuitEvent) isEvent()            {}
func (ReopenEvent) isEvent()          {}
func (FrameEvent) isEvent()           {}
func (ResizeEvent) isEvent()          {}
func (MoveEvent) isEvent()            {}
func (FocusEvent) isEvent()           {}
func (WindowStateEvent) isEvent()     {}
func (CloseEvent) isEvent()           {}
func (ClosedEvent) isEvent()          {}
func (KeyEvent) isEvent()             {}
func (TextEvent) isEvent()            {}
func (CompositionEvent) isEvent()     {}
func (DragEvent) isEvent()            {}
func (MouseMoveEvent) isEvent()       {}
func (MouseEnterEvent) isEvent()      {}
func (MouseButtonEvent) isEvent()     {}
func (ScrollEvent) isEvent()          {}
func (TouchEvent) isEvent()           {}
func (DropEvent) isEvent()            {}
