// Copyright 2026 The ggwd Authors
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

// Package remote is the protocol between an app whose window is shown by another process, the
// viewer, and that viewer. The viewer owns the real window and the GPU; the app opens neither.
// Its frames are drawn by ggfx's remote driver (github.com/ironpark/ggfx/remote), whose batches
// of driver calls this protocol carries, and its input comes from the viewer's window.
//
// An app runs remotely when it is built with the ggwd_remote build tag and EnvSocket names the
// viewer's socket when it starts; otherwise it opens its windows as usual. The tag only links the
// remote backend in: a build with it and the variable unset is an ordinary desktop app.
//
// # Connection
//
// The app connects to the unix socket EnvSocket names, retrying for DialTimeout while the viewer
// starts. Windows has unix sockets since Windows 10 1803. It does not reconnect: an app that finds no viewer, or a viewer of another protocol
// version, fails to start with an error, and an app whose viewer goes away is closed, its window
// gone, and ends with ErrViewerGone. A new app process connects anew; the viewer keeps its window
// and shows the new app in it.
//
//	viewer                          app
//	Welcome (version, driver info) →
//	                               ← Hello (version, pid)
//	Monitors, SystemColorMode      →
//	                               ← OpenWindow (window id, identity, monitor id, ...)
//	Config (window id, size, ...)  →
//	                               ← SharedMemory (size, the file or its name)
//	                               ← Batch (seq, where in the shared memory)
//	Ack (seq)                      →
//	Input, Config, Close,          →
//	  Monitors, SystemColorMode,
//	  MenuSelected, AppEvent
//	                               ← Batch, Idle, OpenWindow, UpdateWindow, CloseWindow,
//	                                 SetTitle, SetSize, SetPosition, SetIcon, SetColorMode,
//	                                 SetDockIcon, SetCursor, TextInput, WindowRequest,
//	                                 SetMenu, UpdateMenuItem, SetTray, RemoveTray,
//	                                 SetClipboard, ClipboardRequest, Closed
//	ClipboardText (seq)            →
//
// The viewer acks a Batch once it has replayed it into the image it shows. The app draws a frame
// when the viewer has acked every batch, so that an animation runs no faster than the viewer
// shows it, or, with one batch in flight, when there is input that batch does not answer, which
// is then drawn at once rather than a viewer's frame later; never with two batches in flight. The
// shared memory has a slot for each: batch n is at offset (n%2)·size/2. A Batch with a
// ReadRequest asks the viewer to replay it and read pixels back, which the viewer answers with
// Pixels instead of Ack.
//
// # The window and menus
//
// The app's OpenWindow carries a window's initial options: its WindowID, optional Identity (for
// viewer hot-restart matching), optional MonitorID, title, size, optional initial position, size
// limits, whether it is resizable, decorated, floating, hidden, maximized, unfocused or mouse
// passthrough, whether its title bar is hidden, optional traffic light position and whether it is
// transparent. The app sends UpdateWindow whenever SetSizeLimits, SetResizable, SetDecorated,
// SetFloating, SetMousePassthrough, SetTitlebarHidden or SetTrafficLights changes one of them.
// SetTitle, SetSize, SetPosition (with optional MonitorID), SetIcon, SetCursor, TextInput and
// WindowRequest forward per-window changes keyed by WindowID; SetColorMode and SetDockIcon forward
// app-wide settings; Config brings back each window's size, scale, position, focus, visibility,
// window state and monitor ID. Monitors and SystemColorMode synchronize the viewer's connected
// displays (plus atomic per-window monitor assignments) and host color mode. SetMenu and
// UpdateMenuItem synchronize the app's native menu bar on the viewer, SetTray and RemoveTray
// manage its system tray icons, and MenuSelected reports activated menu item or tray click IDs
// back to the app. AppEvent forwards process-level Quit and Reopen events.
//
// Text input goes through the viewer's window: the app's TextInput says whether it takes text
// through the platform's input methods, whether ordered IME delivery is enabled, any monotonic
// reset counter / sequence guard, where its caret is and the text around it, and the viewer's
// Input brings back their compositions and committed text (along with ConsumedByIME,
// IMEInputSource, ReplacedText and IMESeq on v8+ connections), as CompositionEvents and TextEvents. Older v7 viewers negotiate down during
// Welcome/Hello and fall back to toggling Enabled false→true for resets. A drag or a drop of files
// onto the viewer's window comes as Input with the files' paths, which the app opens on the same
// machine.
//
// The app's clipboard is the viewer's system's: a ClipboardRequest asks for its text, which the
// viewer answers with a ClipboardText, and a SetClipboard puts text on it. On systems where the
// app reaches the clipboard without a window of its own (macOS, Windows), it may use it directly.
//
// The viewer's Close asks the app to close the window named by WindowID; the app may refuse, as on
// a window of its own. Closing a non-final window sends CloseWindow (after flushing surface
// disposal); closing the final window or terminating the app sends a single Closed.
//
// # Wire format
//
// Every message is a frame: its length as a u32 (the type byte and the payload), the type byte,
// the payload. Numbers are little-endian; a float is a finite IEEE 754 float64; a bool is a byte, 0 or
// 1; a string or a byte array is its length as a u32 and its bytes; a rectangle is four i32. The
// payload of each type is its struct's fields in order, as Encode writes them, and Version
// changes whenever any of them does. On unix systems SharedMemory passes its file as an SCM_RIGHTS
// control message with its frame, and its name is empty; Windows passes no handles over a socket,
// and the name is that of a file mapping in the session's Local namespace, random, which the
// viewer opens and maps, then closes its handle to. A frame is at most MaxFrameSize bytes.
//
// The batches themselves are ggfx's wire format, versioned on their own: the Welcome's driver info
// carries that version, and the app refuses a viewer of another.
package remote
