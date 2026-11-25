// Copyright 2015 Hajime Hoshi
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

//go:build !android && !ios && !js && !nintendosdk && !playstation5

package ui

import (
	"github.com/ironpark/ggwd/internal/glfw"
)

var glfwMouseButtonToMouseButton = map[glfw.MouseButton]MouseButton{
	glfw.MouseButtonLeft:   MouseButton0,
	glfw.MouseButtonMiddle: MouseButton1,
	glfw.MouseButtonRight:  MouseButton2,
	glfw.MouseButton4:      MouseButton3,
	glfw.MouseButton5:      MouseButton4,
}

// glfwModifiers converts GLFW modifier keys to the event's.
func glfwModifiers(mods glfw.ModifierKey) KeyModifiers {
	return KeyModifiers{Shift: mods&glfw.ModShift != 0, Ctrl: mods&glfw.ModControl != 0, Alt: mods&glfw.ModAlt != 0, Meta: mods&glfw.ModSuper != 0}
}

// The touch callback passes glfw's phases on as ui's, so the values must match.
// A difference makes the index out of range, which does not compile.
var _ = [1]struct{}{}[int(TouchPhaseBegan)-int(glfw.TouchBegan)]
var _ = [1]struct{}{}[int(TouchPhaseMoved)-int(glfw.TouchMoved)]
var _ = [1]struct{}{}[int(TouchPhaseEnded)-int(glfw.TouchEnded)]

// touchCallback returns the touch callback of a window, or nil when the app did not ask for
// touch events. Windows makes no mouse events from a touch that the callback takes, so the
// callback exists only with RunOptions.TouchEvents. Other platforms never call it.
func touchCallback(u *glfwBackend, aw AppWindow, enabled bool) glfw.TouchCallback {
	if !enabled {
		return nil
	}
	return func(w *glfw.Window, id int, phase glfw.TouchPhase, x, y float64) {
		x, y = u.cursorPositionInDIP(x, y)
		u.ui.pushEvent(TouchEvent{Window: aw, ID: TouchID(id), Phase: TouchPhase(phase), X: x, Y: y})
	}
}

func (u *glfwBackend) registerInputCallbacks() error {
	aw := u.appWindow()

	if _, err := u.window.SetKeyCallback(func(w *glfw.Window, key glfw.Key, scancode int, action glfw.Action, mods glfw.ModifierKey, consumedByIME, imeInputSource bool) {
		uk, ok := glfwKeyToUIKey[key]
		if !ok {
			return
		}
		u.ui.pushEvent(KeyEvent{
			Window:         aw,
			Key:            uk,
			Pressed:        action != glfw.Release,
			Repeat:         action == glfw.Repeat,
			Modifiers:      glfwModifiers(mods),
			ConsumedByIME:  consumedByIME,
			IMEInputSource: imeInputSource,
		})
	}); err != nil {
		return err
	}

	if _, err := u.window.SetMouseButtonCallback(func(w *glfw.Window, button glfw.MouseButton, action glfw.Action, mods glfw.ModifierKey) {
		// Ignore key repeats for now.
		if action == glfw.Repeat {
			return
		}

		ub, ok := glfwMouseButtonToMouseButton[button]
		if !ok {
			return
		}
		x, y, err := u.window.GetCursorPos()
		if err != nil {
			u.ui.setError(err)
			return
		}
		x, y = u.cursorPositionInDIP(x, y)
		u.ui.pushEvent(MouseButtonEvent{
			Window:    aw,
			Button:    ub,
			Pressed:   action == glfw.Press,
			X:         x,
			Y:         y,
			Modifiers: glfwModifiers(mods),
		})
	}); err != nil {
		return err
	}

	// The character callback skips the characters that are produced with the modifier combinations
	// the platform treats as shortcuts, like Ctrl+= on X11 (#3502).
	if _, err := u.window.SetCharCallback(func(w *glfw.Window, char rune) {
		u.ui.pushEvent(TextEvent{Window: aw, Text: string(char)})
	}); err != nil {
		return err
	}

	if _, err := u.window.SetScrollCallback(func(w *glfw.Window, xoff float64, yoff float64, line float64, mods glfw.ModifierKey, phase glfw.ScrollPhase, precise bool) {
		u.ui.pushEvent(ScrollEvent{Window: aw, X: xoff, Y: yoff, Line: line, Modifiers: glfwModifiers(mods), Phase: ScrollPhase(phase), Precise: precise})
	}); err != nil {
		return err
	}

	// Touch events are opt-in: see touchCallback.
	touchEvents := u.ui.runOptions != nil && u.ui.runOptions.TouchEvents
	if cb := touchCallback(u, aw, touchEvents); cb != nil {
		if _, err := u.window.SetTouchCallback(cb); err != nil {
			return err
		}
	}

	if _, err := u.window.SetCursorPosCallback(func(w *glfw.Window, x, y float64, mods glfw.ModifierKey) {
		x, y = u.cursorPositionInDIP(x, y)
		u.ui.pushEvent(MouseMoveEvent{Window: aw, X: x, Y: y, Modifiers: glfwModifiers(mods)})
	}); err != nil {
		return err
	}
	if _, err := u.window.SetCursorEnterCallback(func(w *glfw.Window, entered bool) {
		u.ui.pushEvent(MouseEnterEvent{Window: aw, Entered: entered})
	}); err != nil {
		return err
	}
	if _, err := u.window.SetFocusCallback(func(w *glfw.Window, focused bool) {
		u.ui.pushEvent(FocusEvent{Window: aw, Focused: focused})
	}); err != nil {
		return err
	}
	// A platform reports the end of minimizing or maximizing here, and nothing else may wake
	// the loop after it to compare the state.
	reportState := func(*glfw.Window, bool) {
		if err := u.reportState(); err != nil {
			u.ui.setError(err)
		}
	}
	if _, err := u.window.SetIconifyCallback(reportState); err != nil {
		return err
	}
	if _, err := u.window.SetMaximizeCallback(reportState); err != nil {
		return err
	}

	return nil
}
