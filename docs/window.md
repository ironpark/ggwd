# Windows and the event loop

ggwd drives a GUI, not a game. A GUI has any number of windows, redraws only
when something changed, and reacts to input as events rather than by polling a
per-tick snapshot. This document is the contract for that model. The legacy `Game`/`RunGame` API is
gone, inside `internal/ui` as well as on the public surface.

## Layers

```
ggwd.Run / ggwd.Window / ggwd.Event              public API (root package)
internal/ui: UserInterface + appWindow/glfwBackend one process, N windows, one loop
ggwd/renderer.Renderer                            one renderer, one surface per window
```

### Renderer contract

Set `RunOptions.Renderer` before calling `Run`. Missing options or a nil renderer
return `ErrNoRenderer` before platform startup. Use `renderer.None` to receive
window events without drawing. Such windows still receive frames and can be
shown after their first frame. A remote app requires a renderer that supports
remote targets.

The [renderer package](../renderer/renderer.go) defines the contract. For
ggfx, [ggui/wdfx](https://pkg.go.dev/github.com/ironpark/ggui/wdfx) supplies
the implementation and exposes the prepared image through `wdfx.Frame(ev)`.

1. On the main thread, ggwd calls `Start` once after platform initialization.
   The returned `Needs` can request shared GL contexts or a Win32 window
   without a redirection bitmap. For GL, ggwd passes a hidden context to
   `UseGLContext` and keeps it alive until shutdown.
2. Each window supplies a `Target` to `NewSurface`. It includes the native
   handles and, when requested, a GL presenter. Use `Target.Platform` for
   backend selection because Wayland can fall back to X11 after `Start`.
3. The main thread updates the surface with `SetState` before drawing.
   On the loop goroutine, ggwd calls `BeginFrame`, then `Prepare` and the
   handler for a drawable surface. Each successful begin has one `End`.
   A background frame has no surface. Remote frames can prepare multiple
   surfaces, including a minimized surface at zero size.
4. `Submit(true)` presents prepared, visible surfaces. `Submit(false)` runs
   queued work without presenting. The loop uses `SubmitResult.Occluded`
   for pacing and calls `Idle` when all desktop windows become inactive.
5. Before destroying a native window, ggwd waits for `ReleaseSync` on the
   loop goroutine. At shutdown `Stop` drains the renderer before the
   platform destroys remaining windows and GL contexts.

In the browser, startup and frames run outside JavaScript callbacks so the
renderer can await promises. Each target carries its own canvas. A renderer
can report the actual drawing buffer size through `DrawableSize`.

### UI: process and windows

`internal/ui` keeps process state and per-window state apart, and nothing of the
process is addressed through a window: there is no primary window.

Process state (`UserInterface`): the main thread, the renderer's
initialization, the monitors, the open windows in creation order, the event
queue, the preferred color mode, the error, and the loop.

Per-window state (`glfwBackend`, or the canvas): the platform handle, its
`renderer.Surface`, the window's settings (`windowSettings`: what `NewWindow` was
given and what the app set since), the DIP size and position bookkeeping,
fullscreen restore data, the cursor shape, a snapshot of its state for the
getters, and an `eventContext` that runs its frames: it hands the prepared surface
to the app as a `FrameEvent` and does nothing else. `appWindow` is what the app
holds; its methods run on the main thread and do nothing once the window is
closed.

What the platform shares between windows is addressed where it belongs: the
preferred color mode is applied to every window, the loop is paced for the
fastest monitor it presented to, and `exp/textinput`'s desktop hooks and
`LogicalPositionToClientPositionInNativePixels` follow the focused window.

### Loop

One iteration of the loop:

1. On the main thread, pump the OS event queue: `PollEvents` if any window has
   a frame pending, `WaitEvents` otherwise. `RequestFrame`, `Wake` and a call
   that needs the main thread while it waits post an empty event so the wait
   ends.
2. Still there, for every window: close it if it asked to (queuing a
   `ClosedEvent`), report a size, position or state the callbacks did not
   (`ResizeEvent`, `MoveEvent`, `WindowStateEvent`), take its snapshot, and
   gather its pixel size and monitor.
3. On the loop's goroutine, dispatch the queued events. Run ends here when no
   window is open, so a handler can still open one on the last `ClosedEvent`.
4. Run a requested `BackgroundFrameEvent` and apply pending window icons.
5. Draw each eligible window with a pending request. During a live resize on
   macOS or Windows, the platform can force an extra frame. ggwd submits it
   and calls `FinishForcedFrame` while the main thread serves nested calls.
6. On Wayland, arm the frame callbacks of presenting windows on the main
   thread immediately before `Submit(true)`. Submit once for the iteration
   and pace the loop at the fastest monitor that presented.

Window creation, destruction and every GLFW call go through the main thread.
The loop goroutine dispatches frame events sequentially.

### Threads

The getters (`Size`, `Position`, `IsVisible`, `IsFocused`, `IsMinimized`,
`IsMaximized`, `IsFullscreen`, `Monitor`, `CursorMode`, `native.Handle`) read
the window's snapshot and never wait for the main thread. The snapshot is taken
every iteration after the OS events, and after every change the app makes, so a
getter returns what a setter set; a change the OS makes shows after the next
iteration, together with its event.

The setters run on the main thread and return after they ran. Called on the
main thread itself, as in a native callback, they run at once, as
`RunOnMainThread` does. Called while the main thread waits for OS events, they
wake it first; called while the loop handles events, they don't, which would
only run another iteration.

## Public API

```go
type Handler interface {
    HandleEvent(Event) error
}
type HandlerFunc func(Event) error

// Run starts the loop and blocks until it ends. The handler receives
// StartEvent first and creates its windows there. Returning Termination
// ends the loop; so does having no window open after the events are handled.
func Run(h Handler, options *RunOptions) error

type RunOptions struct {
    Renderer        renderer.Renderer // required
    SingleThread    bool
    MacOS   MacOSOptions   // PressAndHold
    Windows WindowsOptions // SkipTaskbar
    X11     X11Options     // ClassName, InstanceName
    Wayland WaylandOptions // AppID
    Browser BrowserOptions // Unfocused, Transparent, DisableHiDPI
}

// The zero value is a decorated, visible, fixed-size 640x480 window
// centered on the monitor. Sizes and positions are DIP, rounded to whole ones.
type WindowOptions struct {
    Windows            WindowsWindowOptions
    TitlebarHidden     bool
    TrafficLights      *Point
    Title              string
    Width, Height      float64
    Position           *Point   // on the monitor; nil centers
    Monitor            *Monitor // the monitor it opens on, before it shows; nil is the default
    Resizable, Undecorated, Floating, Hidden, Maximized, Transparent, Unfocused bool
    MinWidth, MinHeight, MaxWidth, MaxHeight float64 // 0 is no limit
}

// A transparent window is a property of its surface; DirectX refuses one.
func NewWindow(o *WindowOptions) (*Window, error) // only while Run runs

type Window struct{ ... }
func (w *Window) Close()                 // closes after the current event; ClosedEvent follows
func (w *Window) RequestFrame()          // ask for one FrameEvent
func (w *Window) SetTitle(string)
func (w *Window) Size() (float64, float64)
func (w *Window) SetSize(float64, float64)
func (w *Window) Position() (float64, float64)
func (w *Window) SetPosition(float64, float64)
func (w *Window) SetPositionOn(*Monitor, float64, float64) // onto another monitor
func (w *Window) SetSizeLimits(minw, minh, maxw, maxh float64) // 0 is no limit
func (w *Window) SetResizable(bool); SetDecorated(bool); SetFloating(bool)
func (w *Window) SetTitlebarHidden(bool); SetTrafficLights(*Point)
func (w *Window) StartDrag(); TitlebarDoubleClick()
func (w *Window) Show(); Hide(); IsVisible() bool
func (w *Window) Maximize(); Minimize(); Restore(); IsMaximized(); IsMinimized()
func (w *Window) SetFullscreen(bool); IsFullscreen() bool
func (w *Window) IsFocused() bool; Focus(); RequestAttention()
func (w *Window) SetIcon([]image.Image); SetMousePassthrough(bool)
func (w *Window) DeviceScaleFactor() float64
func (w *Window) Monitor() *Monitor
func (w *Window) CursorShape(); SetCursorShape(CursorShape)
func (w *Window) CursorMode(); SetCursorMode(CursorMode)
func (w *Window) SetTextInputEnabled(bool)
func (w *Window) SetTextInputOrdered(bool)                            // opt-in IME-before-Key ordering and ConsumedByIME
func (w *Window) ResetTextInput(upToSeq uint64)                       // generation-safe cancel of native IME composition
func (w *Window) SetTextInputRect(x, y, width, height float64)        // caret in client DIP
func (w *Window) SetTextInputContext(before, after string)
func (w *Window) SetTextInputContextAt(before, after string, seq uint64)

func (m *Monitor) Name() string // for people: on Windows mostly "Generic PnP Monitor"
func (m *Monitor) ID() string   // to save: unique among the monitors, kept across restarts
func (m *Monitor) Position() (float64, float64) // its corner in the desktop
func (m *Monitor) Size() (float64, float64)
func (m *Monitor) WorkArea() (x, y, width, height float64) // relative to the monitor
func (m *Monitor) DeviceScaleFactor() float64
func (m *Monitor) RefreshRate() int // 0 when unknown
func AppendMonitors([]*Monitor) []*Monitor

func RunOnMainThread(f func()) // runs f at once on the main thread
func Wake()                    // queue a WakeEvent from any goroutine
```

### Windows custom frames

```go
w, err := ggwd.NewWindow(&ggwd.WindowOptions{
    Title: "Editor", Width: 960, Height: 640,
    Resizable: true, MinWidth: 400, TitlebarHidden: true,
    Windows: ggwd.WindowsWindowOptions{
        Backdrop: ggwd.BackdropMica,
        CornerPreference: ggwd.CornerRound,
    },
})
```

Keep the upper right clear for the system buttons. On a left press in the
empty part of the header, call `w.StartDrag()`. On the second press of a
double-click, call `w.TitlebarDoubleClick()` instead. Windows takes over
the move and ggwd releases the client press. Use `Undecorated` to draw
all the controls yourself. Both modes reserve a six-DIP resize zone at
the edges when resizable and restored.

A maximum width or height disables maximization. Each limit applies
independently. To remove limits, call `w.SetSizeLimits(0, 0, 0, 0)`.

The `Windows` field only affects a local Win32 window. For a floating
palette, set `Owner` to its open document window. Closing the owner
leaves the palette open. `SkipTaskbar` uses a tool window and `NoActivate`
allows showing and clicking a palette without taking focus. Use
`DisableMinimize` and `DisableMaximize` to disable these actions separately.

DWM decides which backdrop, corner and color requests to honor.
Opaque content can cover a backdrop. `Opacity` points to a whole-window
alpha between zero and one and defaults to opaque. It is independent
of per-pixel framebuffer transparency.

### Window positions

A window's position is on its monitor: `Position`, `SetPosition`, `MoveEvent` and
`WindowOptions.Position` measure from the monitor's top-left corner, in its DIP.
`Monitor.Position` places the monitors in one desktop space, so the corner plus
the position is where the window is in the desktop. On macOS that space is
points from the main display's top-left corner, y down; on Windows the virtual
screen's pixels divided by each monitor's own scale, which orders monitors of
different scales as the desktop does but not to scale; on X11 the root window's
pixels divided by the scale all monitors share; on Wayland the compositor owns
window placement, so `Window.Position`/`SetPosition` are unsupported
(`ggwd.Capabilities().WindowPosition == false`) while `Monitor.Position` and
`Monitor.ID` come from `xdg-output-unstable-v1`. To put a window back where it
was, save its monitor's `ID` and its position on it, and open it with
`WindowOptions.Monitor` set to the monitor of that ID, if it is still among
`AppendMonitors`: the window is made hidden, placed there and then shown, so it
does not appear on another monitor first. `ID` is a display UUID on macOS, a
device interface path on Windows, a RandR output name on X11, and an
`xdg_output` name on Wayland; it is empty in a browser and for a remote viewer's
monitor.

Use `ggwd.Capabilities()` to inspect platform window-management features
(`WindowPosition`, `WindowIcon`, `GlobalFocus`, `CursorWarp`, `AlwaysOnTop`,
`ServerDecorations`). On Linux/BSD, `GGWD_PLATFORM` selects between `auto`
(default), `wayland`, and `x11`.

The platform's side of a window is in package `native`, apart from the cross-platform API:

```go
func native.CurrentPlatform() Platform           // cocoa, win32, x11, wayland, browser, remote
func native.Handle(w *Window) uintptr            // NSWindow* / HWND / X11 window (0 on Wayland)
func native.WaylandDisplay() uintptr             // wl_display* on Wayland; 0 elsewhere
func native.WaylandSurface(w *Window) uintptr    // wl_surface* on Wayland; 0 elsewhere
func native.AccessibilityView(w *Window) uintptr // macOS NSView owned by ggwd; 0 elsewhere
func native.SetAccessibilityHandlers(w *Window, children func() uintptr, hitTest func(x, y float64) uintptr)
func native.SetGetObjectHandler(w *Window, f func(wparam, lparam uintptr) (uintptr, bool))
```

Events carry a `Window *Window` field except for app-wide events
(`StartEvent`, `WakeEvent`, `BackgroundFrameEvent`, `SystemColorModeEvent`,
`MonitorEvent`, `QuitEvent` and `ReopenEvent`).

| event | fields | when |
|---|---|---|
| `StartEvent` | | once, before anything else |
| `BackgroundFrameEvent` | | after `RequestBackgroundFrame`, even when all windows are hidden |
| `WakeEvent` | | once for every `Wake` |
| `SystemColorModeEvent` | `Mode ColorMode` | the system's color mode changed; noticed within a second |
| `MonitorEvent` | | a monitor was connected or disconnected; not in the browser |
| `ResizeEvent` | `Width, Height float64` (DIP), `Scale` | right after creation, and whenever the size or scale changes |
| `MoveEvent` | `X, Y float64` (DIP on the monitor) | right after creation, and whenever the window moves; not in the browser |
| `FrameEvent` | `Width, Height int` (pixels), `Scale float64`, `Surface renderer.Surface` | after `RequestFrame`, after a resize, when the window is first shown |
| `FocusEvent` | `Focused bool` | |
| `WindowStateEvent` | `State WindowState` | minimized, maximized, fullscreen or restored, by the app, the user or the platform; the browser reports fullscreen alone |
| `CloseEvent` | | the user asked to close; the window closes after the event unless `KeepOpen()` was called |
| `ClosedEvent` | | the window closed; its last event, after which its methods do nothing |
| `KeyEvent` | `Key`, `Pressed`, `Repeat bool`, `Modifiers Mods`, `ConsumedByIME bool`, `IMEInputSource bool` | OS key repeat; modifiers captured at the event, before later releases; `ConsumedByIME` is set in ordered mode when the IME took the press; `IMEInputSource` is stamped on macOS when a non-ASCII-capable IME input mode is active |
| `TextEvent` | `Text string`, `Replacement *TextRange`, `ReplacedText string`, `Passthrough bool`, `Seq uint64` | committed text; `Replacement` is the UTF-8 byte range around the supplied context's caret that the text replaces, or nil (`ReplacedText` is the matched substring from the main-thread context); `Seq` is the main-thread IME sequence |
| `CompositionEvent` | `Text string`, `Start, End int`, `Replacement *TextRange`, `ReplacedText string`, `Done bool`, `Seq uint64` | macOS, Windows, X11 and Wayland marked text; selection is UTF-8 bytes within Text; Done ends the composition with empty Text; `Seq` is the main-thread IME sequence |
| `MouseMoveEvent` | `X, Y float64`, `Modifiers Mods` | modifiers held as the cursor moved |
| `MouseEnterEvent` | `Entered bool` | the cursor entered or left the client area |
| `MouseButtonEvent` | `Button`, `Pressed`, `X, Y`, `Modifiers Mods` | modifiers held at the press, even one pressed while another window had the focus |
| `ScrollEvent` | `X, Y float64`, `Modifiers Mods`, `Phase ScrollPhase` | in lines: a desktop wheel notch is one; the browser counts 20 DIP or the canvas's height a line |
| `TouchEvent` | `ID TouchID`, `Phase`, `X, Y` | browser; Windows with `WindowsOptions.TouchEvents` |
| `DropEvent` | `Files fs.FS` | |
| `DragEvent` | `Phase DragPhase`, `X, Y float64`, `Files fs.FS` | macOS, Windows and Wayland file drag entered, moved, exited or ended; Files can be nil |

Coordinates in input events are DIP relative to the window's client area;
`FrameEvent.Width` and `Height` are physical pixels. Multiply a DIP length by
`Scale` to convert it to pixels. `Surface` is valid during the event only
and is nil with `renderer.None`.

On Windows, with `WindowsOptions.TouchEvents`, a touch gives `TouchEvent` and no mouse events, and no press-and-hold or gesture events either; without the option, a touch gives the mouse events that Windows makes.

`Window.Close()` closes without a `CloseEvent`; that event is for the user's
close button. Either way a `ClosedEvent` follows, and `Run` returns when no
window is open after the events are handled.

The public events and `internal/ui`'s are kept the same by a test
(`event_parity_test.go`): an event or a field added to one side and not the
other, or lost in the conversion, fails it.

### Native hooks

Native input and accessibility hooks are per window and main-thread marshalled.
Text input is initially enabled. SetTextInputEnabled(false) cancels composition
while leaving plain committed characters and keyboard focus available. Enable it
when an editor gains focus, update the caret rectangle after layout or scrolling,
and supply the surrounding text with `SetTextInputContext` (or `SetTextInputContextAt`
with the last observed IME `Seq` to drop stale snapshots). Do not disable it
between commits: a Korean IME can commit a syllable and mark the next one in the
same OS event. By default (`SetTextInputOrdered(false)`), `CompositionEvent`
and `TextEvent` retain their native order; enabling `SetTextInputOrdered(true)`
delivers IME output ahead of `KeyEvent(Press)` with `ConsumedByIME` populated.
Use `ResetTextInput(upToSeq)` to cancel active composition cleanly without
disabling the input context (browser is a no-op; older v7 remote viewers toggle
`Enabled`).

macOS uses the existing content view as its NSTextInputClient. Its native
selection and replacement ranges are converted from UTF-16 to UTF-8. Windows
uses IMM composition/result messages and positions the native candidate panel.
Committed result messages are handled once, without a duplicate WM_CHAR. X11
gives the input context the window's key presses while text input is enabled
and puts its spot location under the caret. Wayland uses `zwp_text_input_v3`
to report preedit/commit text, surrounding text, and the cursor rectangle.

macOS accessibility gets a lazily created, mouse-transparent NSView owned and
destroyed by ggwd. SetAccessibilityHandlers supplies that view's children as an
autoreleased NSArray and its hit test as an NSAccessibilityElement; hit-test
coordinates are native screen points. The bridge owns its element objects, not
the view. Windows forwards WM_GETOBJECT through SetGetObjectHandler; false
falls through to the default procedure. These synchronous native callbacks
must answer from a snapshot: do not wait for the event handler from them.
Detach callbacks and retire bridge objects before closing their window.
Unsupported platforms return zero for the view and ignore the
accessibility/IME setters.

File drags use Cocoa dragging callbacks, Windows IDropTarget (with one OLE
registration per window, revoked during teardown), and Wayland `wl_data_device`.
X11 and the browser retain DropEvent but do not emit pre-drop DragEvent. Native
drag and composition callbacks request a frame when state changes; they do not
add a polling loop.
Dialogs use the initiating window's native handle, obtained before entering
RunOnMainThread.

In the ggui repository, run `go run ./examples/windowing/nativehooks` to exercise text and file drags in two Metal
windows. `-smoke` injects Cocoa callbacks and checks window isolation, UTF-16
selection conversion, Korean commit/next-mark ordering, replacement ranges,
caret rectangle size, drag phases/coordinates and accessibility attachment.
The smoke test passes on OpenGL too (`GGFX_GRAPHICS_LIBRARY=opengl`). The smoke
injection is macOS-only.

### Gamepads

The loop does not read gamepads. They belong to the process rather than to a window and can only
be polled, so package `gamepad` reads them, and an app that wants them polls it. The loop gives it
what it needs: `RunOnMainThread` for the backends that must be read on the main thread, a window's
native handle for DirectInput, and `Wake` to hand the events it found to the loop, which sleeps
until the window system or a `Wake` has something to report. `gamepad.Start` does this; the
handler takes the events with `Poller.Take` on `WakeEvent`.

## What the event path does not do

- No ticks, no `TPS`, and no polling input at all: `inpututil`,
  `internal/inputstate` and `input.go`'s state functions are gone.
  `KeyEvent.Repeat` replaces `KeyPressDuration`. An application that needs key
  state keeps it from the events.
  `Tick()` still advances once per loop iteration, and the before-update
  hooks run then, so `exp/textinput` keeps working when polled every frame.
- No composition events in the browser yet. Its `exp/textinput` backend
  remains available; macOS, Windows, X11 and Wayland have per-window
  CompositionEvent.
- One canvas on WebGL. DirectX runs several windows, but that was
  cross-compiled only.

## Migration

`Game`, `RunGame` and `RunGameWithOptions` are gone. So are the root-level
functions that addressed the game's primary window: `ScreenSize`,
`ScreenSizeInFullscreen`, `Monitor`, `SetMonitor`, `SetWindowTitle`,
`SetWindowSize` and the rest of `window.go`, the cursor, fullscreen, focus and
vsync functions, and the TPS and FPS-mode API. Use `Window.Size()`,
`Window.Monitor()`, `Window.SetTitle()` and the other `*Window` methods, and
`RunOptions` instead of `RunGameOptions`.

From the API before the window split:

- Sizes and positions are `float64` DIP: `WindowOptions.Width/Height/Min*/Max*`,
  `Window.Size/SetSize/Position/SetPosition/SetSizeLimits` and `Monitor.Size`.
  `WindowOptions.Position` is a `*Point`. A size limit of 0 is no limit
  everywhere; `SetSizeLimits` took -1 for that.
- `RunOptions.ApplePressAndHoldEnabled` is `MacOS.PressAndHold`,
  `SkipTaskbar` is `Windows.SkipTaskbar`, and `X11ClassName`/`X11InstanceName`
  are `X11.ClassName`/`X11.InstanceName`.
- `TextEvent.HasReplacement`, `ReplacementStart` and `ReplacementEnd` are
  `TextEvent.Replacement`, a `*TextRange` that is nil without a replacement.
- Closing the first window no longer ends `Run` while another is open.
