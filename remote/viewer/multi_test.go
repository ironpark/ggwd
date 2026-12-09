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

//go:build ggwd_remote && ((unix && !ios && !android) || windows)

package viewer_test

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	ggfxremote "github.com/ironpark/ggfx/remote"

	"github.com/ironpark/ggwd"
	"github.com/ironpark/ggwd/remote"
	"github.com/ironpark/ggwd/remote/viewer"
)

func runPreRunMonitorsApp() error {
	// Calling AppendMonitors before ggwd.Run when GGWD_REMOTE_SOCKET is set must return nil/empty
	// without initializing local GLFW.
	mons := ggwd.AppendMonitors(nil)
	if len(mons) != 0 {
		return fmt.Errorf("pre-Run AppendMonitors returned %d monitors, want 0", len(mons))
	}
	return nil
}

func runMultiApp() error {
	var w1, w2, w3 *ggwd.Window
	var monitorEvents, colorEvents int
	closeW2InFrame := false
	return ggwd.Run(ggwd.HandlerFunc(func(ev ggwd.Event) error {
		switch ev := ev.(type) {
		case ggwd.StartEvent:
			mons := ggwd.AppendMonitors(nil)
			if len(mons) != 2 {
				return fmt.Errorf("StartEvent AppendMonitors = %d, want 2", len(mons))
			}
			mx, my := mons[1].Position()
			mw, mh := mons[1].Size()
			wx, wy, ww, wh := mons[1].WorkArea()
			if mons[1].ID() != "mon-2" || mons[1].Name() != "External" || mx != 1440 || my != 0 ||
				mw != 2560 || mh != 1440 || wx != 0 || wy != 25 || ww != 2560 || wh != 1415 ||
				mons[1].DeviceScaleFactor() != 1 || mons[1].RefreshRate() != 120 {
				return fmt.Errorf("unexpected mon-2 metadata: id=%q name=%q pos=(%v,%v) size=(%v,%v) work=(%v,%v,%v,%v) scale=%v hz=%d",
					mons[1].ID(), mons[1].Name(), mx, my, mw, mh, wx, wy, ww, wh, mons[1].DeviceScaleFactor(), mons[1].RefreshRate())
			}
			var err error
			w1, err = ggwd.NewWindow(&ggwd.WindowOptions{Title: "win1", Width: 120, Height: 80, Identity: "main", Monitor: mons[0]})
			if err != nil {
				return err
			}
			w2, err = ggwd.NewWindow(&ggwd.WindowOptions{Title: "win2", Width: 200, Height: 100, Identity: "tools", Monitor: mons[1]})
			return err
		case ggwd.FrameEvent:
			if ev.Window == w1 {
				ev.Screen.Fill(color.RGBA{0x11, 0x22, 0x33, 0xff})
				if closeW2InFrame && w2 != nil {
					closeW2InFrame = false
					// Closing another window from inside FrameEvent must not panic on f.Screen(w2).
					w2.Close()
				}
			} else {
				ev.Screen.Fill(color.RGBA{0x44, 0x55, 0x66, 0xff})
			}
		case ggwd.KeyEvent:
			if !ev.Pressed {
				break
			}
			switch ev.Key {
			case ggwd.KeyA:
				ev.Window.SetTitle("key-a")
			case ggwd.KeyP:
				// Move w2 onto mon-1 via SetPositionOn.
				mons := ggwd.AppendMonitors(nil)
				if len(mons) > 0 && w2 != nil {
					w2.SetPositionOn(mons[0], 33, 44)
				}
			case ggwd.KeyB:
				// Request frame on both w1 and w2 so both paint in one batch, and close w2 during w1's FrameEvent.
				closeW2InFrame = true
				w1.RequestFrame()
				if w2 != nil {
					w2.RequestFrame()
				}
			case ggwd.KeyR:
				// Replace pattern: close w1 and open w3 + w4 in the same handler without terminating.
				w1.Close()
				var err error
				w3, err = ggwd.NewWindow(&ggwd.WindowOptions{Title: "win3", Width: 150, Height: 90, Identity: "replaced"})
				if err != nil {
					return err
				}
				w2, err = ggwd.NewWindow(&ggwd.WindowOptions{Title: "win4", Width: 100, Height: 60, Identity: "aux"})
				if err != nil {
					return err
				}
				w1 = w3
			case ggwd.KeyQ:
				// Simulate ggui.App.Close(): close main-first order across TWO surviving windows.
				if w1 != nil {
					w1.Close()
				}
				if w2 != nil {
					w2.Close()
				}
			}
		case ggwd.MonitorEvent:
			monitorEvents++
			w1.SetTitle(fmt.Sprintf("mon-ev=%d w1mon=%s count=%d", monitorEvents, w1.Monitor().ID(), len(ggwd.AppendMonitors(nil))))
		case ggwd.SystemColorModeEvent:
			colorEvents++
			w1.SetTitle(fmt.Sprintf("color-ev=%d mode=%d", colorEvents, ev.Mode))
		}
		return nil
	}), nil)
}

func TestPreRunAppendMonitorsDoesNotInitGLFW(t *testing.T) {
	app, out := startAppMode(t, socketPath(t), "prerun-monitors")
	if err := app.Wait(); err != nil {
		t.Fatalf("prerun-monitors app failed: %v\n%s", err, out)
	}
}

func TestMultiWindowAndMultiMonitor(t *testing.T) {
	v := welcomeMode(t, remote.Version, "multi")
	mons := []remote.Monitor{
		{ID: "mon-1", Name: "Primary", X: 0, Y: 0, Width: 1440, Height: 900, WorkX: 0, WorkY: 25, WorkWidth: 1440, WorkHeight: 875, Scale: 2, RefreshRate: 60},
		{ID: "mon-2", Name: "External", X: 1440, Y: 0, Width: 2560, Height: 1440, WorkX: 0, WorkY: 25, WorkWidth: 2560, WorkHeight: 1415, Scale: 1, RefreshRate: 120},
	}
	v.handshake(mons, uint8(ggwd.ColorModeLight))

	o1 := expect[*remote.OpenWindow](v)
	if o1.WindowID != 1 || o1.Identity != "main" || o1.MonitorID != "mon-1" || o1.Title != "win1" {
		t.Fatalf("o1 = %+v", o1)
	}
	o2 := expect[*remote.OpenWindow](v)
	if o2.WindowID != 2 || o2.Identity != "tools" || o2.MonitorID != "mon-2" || o2.Title != "win2" {
		t.Fatalf("o2 = %+v", o2)
	}

	// Send initial Config for both windows.
	v.send(&remote.Config{WindowID: 1, Width: 120, Height: 80, PixelWidth: 240, PixelHeight: 160, Scale: 2, Focused: true, Visible: true, MonitorID: "mon-1", MonitorWidth: 1440, MonitorHeight: 900, RefreshRate: 60})
	v.send(&remote.Config{WindowID: 2, Width: 200, Height: 100, PixelWidth: 200, PixelHeight: 100, Scale: 1, Focused: false, Visible: true, MonitorID: "mon-2", MonitorWidth: 2560, MonitorHeight: 1440, RefreshRate: 120})

	// Expect both surfaces to render (in one or two batches depending on arrival timing) and ack them.
	seenSurf := map[uint32]bool{}
	deadline := time.Now().Add(5 * time.Second)
	for len(seenSurf) < 2 && time.Now().Before(deadline) {
		m := v.next(time.Until(deadline))
		b, ok := m.(*remote.Batch)
		if !ok {
			t.Fatalf("unexpected %T while waiting for initial multi-window frames", m)
		}
		screens, err := ggfxremote.ScreenSizes(v.shm[b.Offset : b.Offset+b.Length])
		if err != nil {
			t.Fatalf("ScreenSizes: %v", err)
		}
		for _, sd := range screens {
			seenSurf[sd.SurfaceID] = true
		}
		v.send(&remote.Ack{Seq: b.Seq})
	}
	if !seenSurf[1] || !seenSurf[2] {
		t.Fatalf("seen surfaces = %v, want both 1 and 2", seenSurf)
	}

	// Independent input routing by WindowID: send KeyA to window 2 and verify SetTitle targets window 2.
	var seq uint64
	sendKey := func(winID uint32, k ggwd.Key) {
		seq++
		in, _ := viewer.Input(ggwd.KeyEvent{Key: k, Pressed: true})
		in.WindowID = winID
		in.Seq = seq
		v.send(&in)
	}
	sendKey(2, ggwd.KeyA)
	st := v.await("SetTitle for win2", func(m remote.Message) bool {
		s, ok := m.(*remote.SetTitle)
		return ok && s.WindowID == 2 && s.Title == "key-a"
	}).(*remote.SetTitle)
	if st.WindowID != 2 {
		t.Fatalf("SetTitle targeted %d, want 2", st.WindowID)
	}

	// SetPositionOn forwarding with MonitorID.
	sendKey(2, ggwd.KeyP)
	sp := v.await("SetPosition with MonitorID", func(m remote.Message) bool {
		p, ok := m.(*remote.SetPosition)
		return ok && p.WindowID == 2
	}).(*remote.SetPosition)
	if sp.MonitorID != "mon-1" || sp.X != 33 || sp.Y != 44 {
		t.Errorf("SetPosition = %+v, want MonitorID=mon-1 (33, 44)", sp)
	}

	// Live Monitors update atomically updates w1's MonitorID and fires exactly ONE MonitorEvent.
	updatedMons := append([]remote.Monitor(nil), mons...)
	updatedMons[1].Width = 3840
	v.send(&remote.Monitors{
		Monitors:       updatedMons,
		WindowMonitors: []remote.WindowMonitor{{WindowID: 1, MonitorID: "mon-2"}},
	})
	v.await("atomic MonitorEvent", func(m remote.Message) bool {
		s, ok := m.(*remote.SetTitle)
		return ok && s.WindowID == 1 && s.Title == "mon-ev=1 w1mon=mon-2 count=2"
	})

	// SystemColorMode update fires exactly ONE SystemColorModeEvent across 2 windows.
	v.send(&remote.SystemColorMode{Mode: uint8(ggwd.ColorModeDark)})
	v.await("single SystemColorModeEvent", func(m remote.Message) bool {
		s, ok := m.(*remote.SetTitle)
		return ok && s.WindowID == 1 && s.Title == fmt.Sprintf("color-ev=1 mode=%d", ggwd.ColorModeDark)
	})

	// Close w2 from inside w1's FrameEvent: must NOT panic, must flush opDisposeSurface batch BEFORE CloseWindow{2}.
	sendKey(1, ggwd.KeyB)
	var sawFlushBeforeClose bool
	v.await("CloseWindow{2}", func(m remote.Message) bool {
		if b, ok := m.(*remote.Batch); ok {
			if !b.Present {
				sawFlushBeforeClose = true
			}
			v.send(&remote.Ack{Seq: b.Seq})
			return false
		}
		cw, ok := m.(*remote.CloseWindow)
		return ok && cw.WindowID == 2
	})
	if !sawFlushBeforeClose {
		t.Errorf("expected non-presenting flush batch (opDisposeSurface) before CloseWindow{2}")
	}

	// Replace pattern (w1.Close(); NewWindow(w3); NewWindow(w4)) in one handler: opens w3 and w4
	// and sends CloseWindow{1} without exiting.
	sendKey(1, ggwd.KeyR)
	o3 := v.await("OpenWindow{3}", func(m remote.Message) bool {
		o, ok := m.(*remote.OpenWindow)
		return ok && o.WindowID == 3
	}).(*remote.OpenWindow)
	if o3.Identity != "replaced" || o3.Title != "win3" {
		t.Errorf("o3 = %+v", o3)
	}
	v.await("OpenWindow{4}", func(m remote.Message) bool {
		o, ok := m.(*remote.OpenWindow)
		return ok && o.WindowID == 4
	})
	v.await("CloseWindow{1}", func(m remote.Message) bool {
		cw, ok := m.(*remote.CloseWindow)
		return ok && cw.WindowID == 1
	})

	// Give w3 and w4 Configs, then send KeyQ to close both in main-first order (w3 then w4) as
	// ggui.App.Close() does, and verify ONLY a single Closed arrives with NO preceding CloseWindow.
	v.send(&remote.Config{WindowID: 3, Width: 150, Height: 90, PixelWidth: 150, PixelHeight: 90, Scale: 1, Focused: true, Visible: true, MonitorID: "mon-1", MonitorWidth: 1440, MonitorHeight: 900, RefreshRate: 60})
	v.send(&remote.Config{WindowID: 4, Width: 100, Height: 60, PixelWidth: 100, PixelHeight: 60, Scale: 1, Focused: false, Visible: true, MonitorID: "mon-2", MonitorWidth: 2560, MonitorHeight: 1440, RefreshRate: 120})
	v.await("w3/w4 initial frame", func(m remote.Message) bool {
		b, ok := m.(*remote.Batch)
		if !ok {
			return false
		}
		v.send(&remote.Ack{Seq: b.Seq})
		return true
	})

	sendKey(3, ggwd.KeyQ)
	var sawCloseWin bool
	v.await("final Closed", func(m remote.Message) bool {
		if _, ok := m.(*remote.CloseWindow); ok {
			sawCloseWin = true
		}
		_, ok := m.(*remote.Closed)
		return ok
	})
	if sawCloseWin {
		t.Errorf("closing all remaining windows sent CloseWindow before Closed (would destroy mainWin)")
	}
	if err := v.app.Wait(); err != nil {
		t.Fatalf("multi app exited with %v\n%s", err, v.out)
	}
	if strings.Contains(v.out.String(), "panic") {
		t.Fatalf("multi app output contained panic:\n%s", v.out)
	}
}

func runMultiEdgeApp() error {
	var w1, w2, w3 *ggwd.Window
	var focusEvents int
	var replaceInClosed bool
	var closeInFrame bool
	return ggwd.Run(ggwd.HandlerFunc(func(ev ggwd.Event) error {
		switch ev := ev.(type) {
		case ggwd.StartEvent:
			var err error
			w1, err = ggwd.NewWindow(&ggwd.WindowOptions{Title: "edge1", Width: 120, Height: 80})
			if err != nil {
				return err
			}
			// Hide before initial Config, then mutate another option: UpdateWindow must keep Hidden=true
			// and IsVisible() must report false immediately.
			w1.Hide()
			if w1.IsVisible() {
				return fmt.Errorf("w1.IsVisible() = true after Hide() before Config")
			}
			w1.SetFloating(true)
			return nil
		case ggwd.FocusEvent:
			if ev.Window == w1 {
				focusEvents++
				w1.SetTitle(fmt.Sprintf("focus-ev=%d focused=%t", focusEvents, ev.Focused))
			}
		case ggwd.FrameEvent:
			ev.Screen.Fill(color.RGBA{0x11, 0x33, 0x55, 0xff})
			if closeInFrame && ev.Window == w1 {
				closeInFrame = false
				replaceInClosed = true
				w1.Close()
			}
		case ggwd.ClosedEvent:
			if ev.Window == w1 {
				// Closed window contract: Monitor() == nil, DeviceScaleFactor() == 1, IsVisible() == false.
				if w1.Monitor() != nil {
					return fmt.Errorf("closed w1.Monitor() != nil")
				}
				if s := w1.DeviceScaleFactor(); s != 1 {
					return fmt.Errorf("closed w1.DeviceScaleFactor() = %v, want 1", s)
				}
				if w1.IsVisible() {
					return fmt.Errorf("closed w1.IsVisible() = true, want false")
				}
				if replaceInClosed {
					replaceInClosed = false
					var err error
					w2, err = ggwd.NewWindow(&ggwd.WindowOptions{Title: "replacement", Width: 140, Height: 90})
					if err != nil {
						return err
					}
					w3, err = ggwd.NewWindow(&ggwd.WindowOptions{Title: "second", Width: 100, Height: 60})
					return err
				}
			}
		case ggwd.KeyEvent:
			if !ev.Pressed {
				break
			}
			switch ev.Key {
			case ggwd.KeyF:
				closeInFrame = true
				w1.RequestFrame()
			case ggwd.KeyT:
				// Simulate ggui.App.Close() + returning ggwd.Termination directly.
				if w2 != nil {
					w2.Close()
				}
				if w3 != nil {
					w3.Close()
				}
				return ggwd.Termination
			}
		}
		return nil
	}), nil)
}

func TestMultiWindowEdgeCases(t *testing.T) {
	v := welcomeMode(t, remote.Version, "multi-edge")
	v.send(&remote.Monitors{Monitors: []remote.Monitor{
		{ID: "mon-1", Name: "Primary", Width: 1440, Height: 900, Scale: 2, RefreshRate: 60},
	}})
	v.send(&remote.SystemColorMode{Mode: uint8(ggwd.ColorModeLight)})

	v.await("OpenWindow{1}", func(m remote.Message) bool {
		o, ok := m.(*remote.OpenWindow)
		return ok && o.WindowID == 1
	})
	// Expect RequestHide followed by UpdateWindow preserving Hidden=true and Floating=true.
	v.await("RequestHide", func(m remote.Message) bool {
		r, ok := m.(*remote.WindowRequest)
		return ok && r.WindowID == 1 && r.Request == remote.RequestHide
	})
	uw := v.await("UpdateWindow preserving Hidden", func(m remote.Message) bool {
		u, ok := m.(*remote.UpdateWindow)
		return ok && u.WindowID == 1
	}).(*remote.UpdateWindow)
	if !uw.Options.Hidden || !uw.Options.Floating {
		t.Fatalf("UpdateWindow after Hide+SetFloating = Hidden:%t Floating:%t, want true, true", uw.Options.Hidden, uw.Options.Floating)
	}

	// Unfocused initial Config must fire FocusEvent{Focused: false} once, and a second
	// unfocused Config must not fire it again.
	cfg1 := &remote.Config{
		WindowID: 1, Width: 120, Height: 80, PixelWidth: 120, PixelHeight: 80,
		Scale: 1, Focused: false, Visible: true, MonitorID: "mon-1",
		MonitorWidth: 1440, MonitorHeight: 900, RefreshRate: 60,
	}
	v.send(cfg1)
	v.await("initial FocusEvent(false)", func(m remote.Message) bool {
		if b, ok := m.(*remote.Batch); ok {
			v.send(&remote.Ack{Seq: b.Seq})
			return false
		}
		s, ok := m.(*remote.SetTitle)
		return ok && s.WindowID == 1 && s.Title == "focus-ev=1 focused=false"
	})
	// Wait for initial frame batch ack.
	v.await("w1 frame", func(m remote.Message) bool {
		b, ok := m.(*remote.Batch)
		if !ok {
			return false
		}
		v.send(&remote.Ack{Seq: b.Seq})
		return true
	})

	// Minimized window (PixelWidth: 0, PixelHeight: 0) with input must answer Idle without spinning.
	minCfg := *cfg1
	minCfg.PixelWidth, minCfg.PixelHeight = 0, 0
	minCfg.State = uint8(ggwd.WindowStateMinimized)
	v.send(&minCfg)
	v.send(&remote.Input{WindowID: 1, Seq: 50, Kind: remote.InputMouseMove, X: 1, Y: 1})
	v.await("Idle{50} while minimized", func(m remote.Message) bool {
		if b, ok := m.(*remote.Batch); ok {
			v.send(&remote.Ack{Seq: b.Seq})
			return false
		}
		idle, ok := m.(*remote.Idle)
		return ok && idle.InputSeq == 50
	})

	// Restore w1, trigger FrameEvent that closes w1; ClosedEvent opens w2 and w3 BEFORE drainCloses,
	// so app must NOT send Closed and must instead send OpenWindow{2}, OpenWindow{3}, CloseWindow{1}.
	v.send(cfg1)
	v.send(&remote.Input{WindowID: 1, Seq: 51, Kind: remote.InputKey, Key: int(ggwd.KeyF), Pressed: true})
	var gotO2, gotO3, gotCW1 bool
	v.await("replacement open+close", func(m remote.Message) bool {
		switch m := m.(type) {
		case *remote.Batch:
			v.send(&remote.Ack{Seq: m.Seq})
		case *remote.Closed:
			t.Fatalf("received premature Closed before ClosedEvent could open replacement window")
		case *remote.OpenWindow:
			if m.WindowID == 2 {
				gotO2 = true
			}
			if m.WindowID == 3 {
				gotO3 = true
			}
		case *remote.CloseWindow:
			if m.WindowID == 1 {
				gotCW1 = true
			}
		}
		return gotO2 && gotO3 && gotCW1
	})

	// Now give w2 and w3 Configs, then send KeyT which closes both and returns ggwd.Termination
	// directly (like ggui.App.Close / last-window CloseEvent). Viewer MUST receive remote.Closed
	// with NO preceding CloseWindow.
	cfg2 := *cfg1
	cfg2.WindowID = 2
	cfg3 := *cfg1
	cfg3.WindowID = 3
	v.send(&cfg2)
	v.send(&cfg3)
	v.send(&remote.Input{WindowID: 2, Seq: 52, Kind: remote.InputKey, Key: int(ggwd.KeyT), Pressed: true})
	var sawCloseWin bool
	v.await("Closed on RegularTermination", func(m remote.Message) bool {
		switch m := m.(type) {
		case *remote.Batch:
			v.send(&remote.Ack{Seq: m.Seq})
		case *remote.CloseWindow:
			sawCloseWin = true
		case *remote.Closed:
			return true
		}
		return false
	})
	if sawCloseWin {
		t.Errorf("RegularTermination sent CloseWindow before Closed")
	}
	if err := v.app.Wait(); err != nil {
		t.Fatalf("multi-edge app exited with %v\n%s", err, v.out)
	}
	if strings.Contains(v.out.String(), "panic") {
		t.Fatalf("multi-edge app output contained panic:\n%s", v.out)
	}
}
