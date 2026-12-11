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

//go:build ggwd_remote && ((unix && !android && !ios) || windows) && !nintendosdk && !playstation5

package ui

import (
	"bytes"
	"image"
	"image/png"
	"sync"
	"sync/atomic"

	"github.com/ironpark/ggfx/host"
	"github.com/ironpark/ggwd/remote"
)

// remoteWindow is one app window shown by the viewer. Its methods may be called from any
// goroutine and do nothing once closed.
type remoteWindow struct {
	id                 uint32
	r                  *remoteUI
	context            *eventContext
	handle             any
	closed             atomic.Bool
	fallbackMonitor    *Monitor
	requestedMonitorID string

	// surface is created in newWindow and disposed on the loop goroutine in drainCloses (outside
	// any frame).
	surface *host.Surface

	// Guarded by r.mu.
	committed     bool
	cfg           remote.Config
	haveCfg       bool
	minimizedSent bool

	// mu guards mutable window options and cursor/text-input state mirrored to the viewer.
	mu           sync.Mutex
	cursor       CursorShape
	mode         CursorMode
	options      remote.OpenWindow
	textInput    remote.TextInput
	contextDirty bool
	imeUserSeq   atomic.Uint64
}

var _ AppWindow = (*remoteWindow)(nil)

func (w *remoteWindow) config() remote.Config {
	if w.closed.Load() {
		return remote.Config{}
	}
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	return w.cfg
}

func (w *remoteWindow) configWithState() (remote.Config, bool) {
	if w.closed.Load() {
		return remote.Config{}, false
	}
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	return w.cfg, w.haveCfg
}

// Close schedules the window to close: it pushes ClosedEvent and hands surface disposal and
// CloseWindow/Closed messaging to the loop goroutine outside any active frame.
func (w *remoteWindow) Close() {
	if !w.closed.CompareAndSwap(false, true) {
		return
	}
	r := w.r
	r.u.pushEvent(ClosedEvent{Window: w})
	r.mu.Lock()
	r.pendingCloses = append(r.pendingCloses, w)
	r.mu.Unlock()
	r.wakeLoop()
}

func (w *remoteWindow) RequestFrame() {
	if w.closed.Load() {
		return
	}
	w.context.requestFrame()
	w.r.wakeLoop()
}

func (w *remoteWindow) SetTitle(title string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() || w.options.Title == title {
		return
	}
	w.options.Title = title
	_ = w.r.send(&remote.SetTitle{WindowID: w.id, Title: title})
}

// setOptions sends UpdateWindow to the viewer after f changed the window's mutable options.
func (w *remoteWindow) setOptions(f func(o *remote.OpenWindow)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return
	}
	o := w.options
	f(&o)
	if o == w.options {
		return
	}
	w.options = o
	_ = w.r.send(&remote.UpdateWindow{WindowID: w.id, Options: o})
}

func (w *remoteWindow) SetSizeLimits(minw, minh, maxw, maxh int) {
	limit := func(v int) float64 {
		if v <= 0 {
			return -1
		}
		return float64(v)
	}
	w.setOptions(func(o *remote.OpenWindow) {
		o.MinWidth, o.MinHeight, o.MaxWidth, o.MaxHeight = limit(minw), limit(minh), limit(maxw), limit(maxh)
	})
}

func (w *remoteWindow) SetResizingMode(mode WindowResizingMode) {
	w.setOptions(func(o *remote.OpenWindow) { o.Resizable = mode == WindowResizingModeEnabled })
}

func (w *remoteWindow) SetDecorated(decorated bool) {
	w.setOptions(func(o *remote.OpenWindow) { o.Decorated = decorated })
}

func (w *remoteWindow) SetFloating(floating bool) {
	w.setOptions(func(o *remote.OpenWindow) { o.Floating = floating })
}

func (w *remoteWindow) SetTitlebarHidden(hidden bool) {
	w.setOptions(func(o *remote.OpenWindow) { o.TitlebarHidden = hidden })
}

func (w *remoteWindow) SetTrafficLights(x, y int, set bool) {
	w.setOptions(func(o *remote.OpenWindow) {
		o.TrafficLightsSet = set
		if set {
			o.TrafficLightsX, o.TrafficLightsY = float64(x), float64(y)
		} else {
			o.TrafficLightsX, o.TrafficLightsY = 0, 0
		}
	})
}

func (w *remoteWindow) SetMousePassthrough(enabled bool) {
	w.setOptions(func(o *remote.OpenWindow) { o.MousePassthrough = enabled })
}

func (w *remoteWindow) sendRequest(req uint8) {
	if w.closed.Load() {
		return
	}
	_ = w.r.send(&remote.WindowRequest{WindowID: w.id, Request: req})
}

func (w *remoteWindow) StartDrag()           { w.sendRequest(remote.RequestStartDrag) }
func (w *remoteWindow) TitlebarDoubleClick() { w.sendRequest(remote.RequestTitlebarDoubleClick) }
func (w *remoteWindow) Maximize()            { w.sendRequest(remote.RequestMaximize) }
func (w *remoteWindow) Minimize()            { w.sendRequest(remote.RequestMinimize) }
func (w *remoteWindow) Restore()             { w.sendRequest(remote.RequestRestore) }
func (w *remoteWindow) Focus()               { w.sendRequest(remote.RequestFocus) }
func (w *remoteWindow) RequestAttention()    { w.sendRequest(remote.RequestAttention) }

func (w *remoteWindow) SetVisible(visible bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return
	}
	w.options.Hidden = !visible
	req := uint8(remote.RequestHide)
	if visible {
		req = remote.RequestShow
	}
	_ = w.r.send(&remote.WindowRequest{WindowID: w.id, Request: req})
}

func (w *remoteWindow) SetFullscreen(fullscreen bool) {
	if fullscreen {
		w.sendRequest(remote.RequestFullscreenEnter)
	} else {
		w.sendRequest(remote.RequestFullscreenExit)
	}
}

func (w *remoteWindow) SetSize(width, height int) {
	if w.closed.Load() {
		return
	}
	_ = w.r.send(&remote.SetSize{WindowID: w.id, Width: float64(width), Height: float64(height)})
}

func (w *remoteWindow) SetPosition(x, y int) {
	if w.closed.Load() {
		return
	}
	_ = w.r.send(&remote.SetPosition{WindowID: w.id, X: float64(x), Y: float64(y)})
}

func (w *remoteWindow) SetPositionOn(m *Monitor, x, y int) {
	if w.closed.Load() {
		return
	}
	var monID string
	if m != nil {
		monID = m.ID()
	}
	_ = w.r.send(&remote.SetPosition{WindowID: w.id, MonitorID: monID, X: float64(x), Y: float64(y)})
}

func (w *remoteWindow) SetIcon(iconImages []image.Image) {
	if w.closed.Load() {
		return
	}
	var encoded [][]byte
	for _, img := range iconImages {
		if img == nil {
			continue
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err == nil {
			encoded = append(encoded, buf.Bytes())
		}
	}
	_ = w.r.send(&remote.SetIcon{WindowID: w.id, Icons: encoded})
}

// setTextInput tells the viewer the window's text input state after f changed it, if it did.
func (w *remoteWindow) setTextInput(f func(t *remote.TextInput)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return
	}
	t := w.textInput
	f(&t)
	t.WindowID = w.id
	if t == w.textInput {
		return
	}
	w.textInput = t
	_ = w.r.send(&t)
}

func (w *remoteWindow) noteRemoteInput(in *remote.Input) {
	// The viewer's native window advances or trims its own surrounding text on a commit and on
	// a composition that replaces surrounding text, so the app's next context must go again
	// even when it equals the last one sent.
	if (in.Kind == remote.InputText && (in.Text != "" || in.HasReplacement)) ||
		(in.Kind == remote.InputComposition && in.HasReplacement) {
		w.mu.Lock()
		w.contextDirty = true
		w.mu.Unlock()
	}
	if in.IMESeq == 0 {
		return
	}
	if in.Kind == remote.InputText || (in.Kind == remote.InputComposition && !in.Done) {
		for {
			cur := w.imeUserSeq.Load()
			if in.IMESeq <= cur || w.imeUserSeq.CompareAndSwap(cur, in.IMESeq) {
				return
			}
		}
	}
}

func (w *remoteWindow) SetTextInputEnabled(enabled bool) {
	w.setTextInput(func(t *remote.TextInput) { t.Enabled = enabled })
}

func (w *remoteWindow) SetTextInputOrdered(ordered bool) {
	if w.r.protoVersion < remote.Version {
		return
	}
	w.setTextInput(func(t *remote.TextInput) { t.Ordered = ordered })
}

func (w *remoteWindow) ResetTextInput(upToSeq uint64) {
	if upToSeq != 0 && w.imeUserSeq.Load() > upToSeq {
		return
	}
	if w.r.protoVersion < remote.Version {
		// Older v7 viewers have no explicit ResetCounter; toggle Enabled false -> true.
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.closed.Load() || !w.textInput.Enabled {
			return
		}
		off := w.textInput
		off.WindowID = w.id
		off.Enabled = false
		_ = w.r.send(&off)
		on := w.textInput
		on.WindowID = w.id
		on.Enabled = true
		_ = w.r.send(&on)
		return
	}
	w.setTextInput(func(t *remote.TextInput) {
		t.ResetCounter++
		t.ResetUpToSeq = upToSeq
	})
}

func (w *remoteWindow) SetTextInputContext(before, after string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return
	}
	if !w.contextDirty && w.textInput.Before == before && w.textInput.After == after && !w.textInput.HasContextSeq {
		return
	}
	t := w.textInput
	t.WindowID = w.id
	t.Before, t.After = before, after
	t.HasContextSeq = false
	t.ContextSeq = 0
	w.textInput = t
	w.contextDirty = false
	_ = w.r.send(&t)
}

func (w *remoteWindow) SetTextInputContextAt(before, after string, seq uint64) {
	if w.r.protoVersion < remote.Version {
		w.SetTextInputContext(before, after)
		return
	}
	if seq < w.imeUserSeq.Load() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return
	}
	if !w.contextDirty && w.textInput.Before == before && w.textInput.After == after {
		return
	}
	t := w.textInput
	t.WindowID = w.id
	t.Before, t.After = before, after
	t.HasContextSeq = true
	t.ContextSeq = seq
	w.textInput = t
	w.contextDirty = false
	_ = w.r.send(&t)
}

func (w *remoteWindow) SetTextInputRect(x, y, width, height float64) {
	w.setTextInput(func(t *remote.TextInput) { t.X, t.Y, t.Width, t.Height = x, y, width, height })
}

// Size returns the viewer's window's size in device-independent pixels.
func (w *remoteWindow) Size() (int, int) {
	c := w.config()
	return int(c.Width), int(c.Height)
}

func (w *remoteWindow) Position() (int, int) {
	c := w.config()
	return int(c.X), int(c.Y)
}

func (w *remoteWindow) IsVisible() bool {
	if w.closed.Load() {
		return false
	}
	c, have := w.configWithState()
	if !have {
		w.mu.Lock()
		hidden := w.options.Hidden
		w.mu.Unlock()
		return !hidden
	}
	return c.Visible
}

func (w *remoteWindow) IsMaximized() bool {
	return WindowState(w.config().State) == WindowStateMaximized
}

func (w *remoteWindow) IsMinimized() bool {
	return WindowState(w.config().State) == WindowStateMinimized
}

func (w *remoteWindow) IsFullscreen() bool {
	return WindowState(w.config().State) == WindowStateFullscreen
}

func (w *remoteWindow) IsFocused() bool { return w.config().Focused }

func (w *remoteWindow) DeviceScaleFactor() float64 {
	if s := w.config().Scale; s > 0 {
		return s
	}
	if m := w.Monitor(); m != nil {
		return m.DeviceScaleFactor()
	}
	return 1
}

func (w *remoteWindow) Monitor() *Monitor {
	if w.closed.Load() {
		return nil
	}
	r := w.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.monitors) > 0 {
		if id := w.cfg.MonitorID; id != "" {
			for _, m := range r.monitors {
				if m.ID() == id {
					return m
				}
			}
		}
		if !w.haveCfg && w.requestedMonitorID != "" {
			for _, m := range r.monitors {
				if m.ID() == w.requestedMonitorID {
					return m
				}
			}
		}
		return r.monitors[0]
	}
	return w.fallbackMonitor
}

func (w *remoteWindow) CursorShape() CursorShape {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cursor
}

func (w *remoteWindow) SetCursorShape(shape CursorShape) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() || w.cursor == shape {
		return
	}
	w.cursor = shape
	msg := &remote.SetCursor{WindowID: w.id, Shape: uint8(w.cursor), Mode: uint8(w.mode)}
	_ = w.r.send(msg)
}

func (w *remoteWindow) CursorMode() CursorMode {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.mode
}

func (w *remoteWindow) SetCursorMode(mode CursorMode) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() || w.mode == mode {
		return
	}
	w.mode = mode
	msg := &remote.SetCursor{WindowID: w.id, Shape: uint8(w.cursor), Mode: uint8(w.mode)}
	_ = w.r.send(msg)
}

func (w *remoteWindow) Handle() any          { return w.handle }
func (w *remoteWindow) SetHandle(handle any) { w.handle = handle }

// There is no local native window in remote mode, so no native handle and no local accessibility tree.
func (w *remoteWindow) NativeHandle() uintptr      { return 0 }
func (w *remoteWindow) WaylandSurface() uintptr    { return 0 }
func (w *remoteWindow) AccessibilityView() uintptr { return 0 }
func (w *remoteWindow) SetAccessibilityHandlers(children func() uintptr, hitTest func(x, y float64) uintptr) {
}
func (w *remoteWindow) SetGetObjectHandler(func(wparam, lparam uintptr) (uintptr, bool)) {}
func (w *remoteWindow) MouseDownEvent() uintptr                                          { return 0 }
func (w *remoteWindow) CancelMousePress()                                                {}
func (w *remoteWindow) ExportWaylandHandle() (string, func())                            { return "", func() {} }
func (w *remoteWindow) StartWaylandDrag([]DragOffer, func(bool)) error                   { return ErrDragUnsupported }
func (w *remoteWindow) ActivateWithToken(string) bool                                    { return false }
