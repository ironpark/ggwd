# Fork notice

ggwd is the window system of [ggui](https://github.com/ironpark/ggui), split out of
[ggfx](https://github.com/ironpark/ggfx), which is itself a fork of
[Ebitengine](https://github.com/hajimehoshi/ebiten) at tag `v2.10.2`. The window code here is
Ebitengine's `internal/ui`, `internal/glfw` and the root package's window API, changed as below.
The application supplies a renderer through `ggwd/renderer`. The history before the split is in ggfx.

Upstream commits to `internal/ui` and `internal/glfw` are cherry-picked here with their paths
rewritten; they are not expected to merge cleanly.

## ggip is merged in

The input vocabulary was ggip's, a module of its own, and ggwd defined its own keys, buttons and
modifiers from the same code values, which a third module converted. The two are one now: ggwd's
`Key` has ggip's `Code`, `KeyFromCode` and `KeyFromName`, the events carry `Mods` in place of
`KeyModifiers`, and `Keyboard`, `Chord`, `gamepad` and `gamepaddb` moved here as they were.
ggfxinput's gamepad poller is `gamepad.Poller`.

## Names

The build tags are `ggwdsinglethread` and `ggwdxlibcheck`, and Ebitengine's still work. The
Objective-C classes and the browser's elements ggwd registers are named for ggwd, not
Ebitengine, and the default X11 `WM_CLASS` is the executable's name rather than
`Ebitengine-Application`. The browser's options are `RunOptions.Browser`.

## A hidden window renders

`shouldPresentFrame` returns false both for a window the OS hid, by occluding or
iconifying it, and for a window the app asked to keep hidden. Upstream skipped
the frame in both cases, which made `WindowOptions.Hidden` a window that never
draws. The two are now separate: a hidden-on-purpose window runs its frames and
skips the buffer swap alone, so it is a rendering target for a screenshot dumper
that should not show anything. The loop skips a frame that cannot render, and
`renderFrame` reports only whether the frame ran; the loop presents it when the
window can show it.
An occluded window still skips the frame, which is what keeps the loop off the
GPU when nothing can be seen.

## Every change of size is a ResizeEvent

Upstream reported a resize only from the default framebuffer-size callback, which is swapped
out while a resize the app asked for waits for the framebuffer, and which ignores a window in
fullscreen. Such a resize reached the app as no event, and its frame was drawn at the old size.
Each loop iteration now compares the window's size and scale with what it last reported
(`reportSize`), and so does the end of every wait for the framebuffer: a difference is a
`ResizeEvent` and a frame request. The framebuffer is compared too, since on macOS it follows the
window a little later. A size that changes while events are dispatched makes the size gathered
for that iteration's frame stale, so the frame waits for the next iteration instead of being drawn
at the old size and using up the request.

A `WindowStateEvent` reports a window minimized, maximized, made fullscreen or restored, whoever
did it. Each loop iteration compares the state with the one last reported, as it does the size,
and so do GLFW's iconify and maximize callbacks: a platform reports the end of minimizing there,
and nothing may wake the loop after it. The browser reports fullscreen alone.

`MouseButtonEvent` and `ScrollEvent` carry the modifier keys held at the event, which GLFW passes
to the button callback and which the scroll callback now gets too (from the `NSEvent`,
`GetKeyState` or the X button state). An app that tracked the modifiers from key events missed a
modifier pressed while another window had the focus. `ScrollEvent` is in lines on every platform:
the browser's deltas, which upstream passed through in whatever unit `deltaMode` named, count 20
pixels or the canvas's height a line.

## X11 composes on the event path

An X11 window reports its on-the-spot preedit as `CompositionEvent`, as macOS and Windows
report their marked text, and its committed text arrives as `TextEvent` through the character
callback as before. `SetTextInputEnabled` gives the input context the window's key presses or
takes them back (`XSetICFocus`/`XUnsetICFocus`, resetting the composition), and
`SetTextInputRect` sets its spot location under the caret. While text input is enabled, a key
press the input method filters waits for it to decline the key, which `exp/textinput` used to
switch on for its sessions alone. `exp/textinput`'s X11 backend still works, and its handlers
take precedence where they are set.

`Wake` queues a `WakeEvent`, which is for no window and is dispatched whether or not any window
draws, so that work handed over from another goroutine reaches the handler while every window is
hidden or covered.

## Windows and the event loop

`Run`, `NewWindow`, `Window` and the event types in `app.go`, `window.go` and `events.go` are the API a
GUI uses: any number of windows, frames on request, input as events. The
design and the per-driver status are in [docs/window.md](docs/window.md).
The test suite runs on it: `internal/testing.MainWithRunLoop` opens one
window and runs the tests in its first frame. The legacy `Game`/`RunGame` API
is gone from the public surface, along with the root-level functions that
addressed the game's primary window; `*Window` carries them per window.

There is no primary window. Upstream's process-level settings addressed the first window, and
three of them still did after the split: closing the first window ended `Run` while others were
open, `SetPreferredColorMode` reached the first window's title bar alone, and the loop was paced
for the first window's monitor. The settings that are the process's (the color mode, the
pacing, `exp/textinput`'s desktop hooks) now address every window or the focused one, the
per-window ones are `windowSettings` on each window, and a window closes the same way whichever
it is. `Run` ends when no window is open once the events are handled, so the `ClosedEvent` of the
last window can still open one. `Window.SetIcon`, which applied the icon of no window, applies it
at once, or once the window leaves fullscreen.

A window's getters read a snapshot of its state, which the main thread takes every iteration and
after every change the app makes, and they never wait for the main thread. The setters, and
`RunOnMainThread`, wake the main thread when it waits in `WaitEvents`, which serves no call until
the OS has an event, so a call from another goroutine used to wait for the next OS event. Called
on the main thread itself, as in a native callback, they run at once instead of blocking
forever.

A queued event does not wait for the next OS event either. The loop does not start a wait while
one is queued, and on macOS, where AppKit also calls back from its run loop inside the wait, as when
the screens change, queuing one ends it.

The events report what a GUI needs without polling: `MoveEvent`, `MouseEnterEvent`,
`ClosedEvent`, `SystemColorModeEvent` and `MonitorEvent`, and `MouseMoveEvent` carries the
modifier keys, as the button and scroll events do. GLFW's cursor position callback passes them
for that, from the `NSEvent`, `GetKeyState` or the X event's state.

On Windows, with `WindowsOptions.TouchEvents`, a touch is a `TouchEvent` from the pointer messages, and it makes no mouse events.

Upstream chose a monitor for the game's one window with `SetMonitor`. Here a window chooses its
own: `WindowOptions.Monitor` places it on a monitor before it is first shown, and
`Window.SetPositionOn` moves it onto another. A monitor says where it is in the desktop with
`Monitor.Position`, and which it is with `Monitor.ID`, which unlike its name tells two monitors of
one model apart and is kept across restarts, so that an app can save it. On macOS a hidden
window's monitor is the screen its frame is on, where it was the main screen.

On macOS, `RunOnMainThread` runs each function inside an autorelease pool
of its own. The main thread's loop has no pool around the functions it is
handed, so without one every object they autoreleased lived as long as the
process.

## The main thread serves AppKit between calls

On macOS the main thread waited on a channel while the loop's goroutine drew and
presented a frame. A web view in the window gets its input and puts up its
frames on that thread, so it stood still for as long. `OSThread` now waits in
the main run loop (`Waiter`, `glfw.MainRunLoopWaiter`), which a call wakes. The
window's own events still wait for `pumpEvents`, and a nested loop waits as before.

## The content scale is a float64

GLFW gives a content scale as a `float32`, which most fractional scales do not fit: an output at 1.6
was 1.600000023841858 to the app, and 2560 pixels there were not 1600. `GetContentScale` and its
callback pass a `float64`, as each system's scale is worked out in one.

## Not done yet

- IME composition on the event path in the browser, which still uses
  `exp/textinput` for it. Once it has one, `exp/textinput` can go: the
  Composer and its sessions are UI-level and live in ggui.
- Runtime validation of Windows native hooks (OLE drag-over, IMM composition,
  WM_GETOBJECT); they are implemented and cross-built. macOS native hooks have
  a two-window smoke test in ggui’s `examples/windowing/nativehooks`.
- X11's input method was only checked by injecting the preedit into the window:
  no ibus or fcitx ran against it.
- The `!android && !ios && !js && !nintendosdk && !playstation5` build
  constraint is still spelled out across `internal/ui`, where `!js` would do.
- The deprecated v2.1 key aliases (`KeyDown`, `Key0`, ...) that `genkeys.go`
  emits into `keys.go`.

