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
	stdcontext "context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ironpark/ggfx/host"
	ggfxremote "github.com/ironpark/ggfx/remote"
	"github.com/ironpark/ggwd/internal/colormode"
	"github.com/ironpark/ggwd/internal/file"
	"github.com/ironpark/ggwd/internal/hook"
	"github.com/ironpark/ggwd/internal/thread"
	"github.com/ironpark/ggwd/remote"
)

func init() {
	newRemoteBackend = newRemoteUI
	remoteEnvActive = func() bool { return os.Getenv(remote.EnvSocket) != "" }
}

// newRemoteUI returns the remote backend when the environment names a viewer's socket.
func newRemoteUI(u *UserInterface) remoteBackend {
	path := os.Getenv(remote.EnvSocket)
	if path == "" {
		return nil
	}
	r := &remoteUI{
		u:      u,
		path:   path,
		wake:   make(chan struct{}, 1),
		pixels: make(chan *remote.Pixels, 1),
		wins:   map[uint32]*remoteWindow{},
	}
	r.cond = sync.NewCond(&r.mu)
	r.defaultMonitor = &Monitor{virtual: remoteMonitorSnapshot{}}
	return r
}

// remoteUI runs the app with its windows shown by a viewer: see package ggwd/remote. The app
// draws through ggfx's remote driver, whose batches it puts in shared memory for the viewer, and
// takes its input, its windows' sizes and scales, its monitors, and the system's color mode from
// the viewer.
type remoteUI struct {
	u    *UserInterface
	path string
	conn *remote.Conn
	wake chan struct{}

	// defaultMonitor is returned when no monitor snapshot has arrived and no window is open.
	defaultMonitor *Monitor

	// appMsgM serializes flushing queued pre-OpenWindow app messages with subsequent live
	// app-level messages (color mode, dock icon, menu, trays) without holding mu across conn.Send.
	appMsgM sync.Mutex

	// mu guards what the connection's reader, window methods, and the loop share.
	mu                  sync.Mutex
	cond                *sync.Cond
	nextWinID           uint32
	wins                map[uint32]*remoteWindow
	winOrder            []uint32
	pendingCloses       []*remoteWindow
	hadWindow           bool
	closedSent          bool
	monitors            []*Monitor
	rawMonitors         []remote.Monitor
	monitorsInitialized bool
	colorModeVal        colormode.ColorMode
	haveColorMode       bool
	gone                bool // the connection ended
	protoVersion        uint16
	// connReady is set once the viewer welcomed the app, and conn may be used from any goroutine.
	connReady bool
	// windowOpened is set once the first OpenWindow has been sent; app-level messages sent earlier
	// are queued here and flushed right after OpenWindow so the handshake order holds.
	windowOpened        bool
	pendingColorModeSet bool
	pendingColorMode    colormode.ColorMode
	pendingDockIconSet  bool
	pendingDockIcon     bool
	pendingMenu         *remote.SetMenu
	pendingMenuUpdates  []*remote.UpdateMenuItem
	pendingTrays        []remote.Message
	menuSelected        []int

	// busy is which of the shared memory's two slots hold a batch the viewer has not acked yet,
	// and busyInput the input the frame in each answers. See frameReady for when there may be
	// two.
	busy      [2]bool
	busyInput [2]uint64

	// pixels carries the viewer's answer to a read of pixels.
	pixels chan *remote.Pixels

	// clipboard holds the clipboard requests waiting for the viewer's answer, by Seq.
	clipboardM    sync.Mutex
	clipboardSeq  uint64
	clipboardWait map[uint64]chan *remote.ClipboardText

	// lastInput is the Seq of the last input queued for the app.
	lastInput atomic.Uint64

	// What the loop and the render thread share; a frame's flush is synchronous, so they take turns.
	shm       *remote.SharedMemory
	shmBytes  []byte // two slots of len(shmBytes)/2 bytes
	seq       uint64
	input     atomic.Uint64 // the input the frame being flushed answers
	presented bool          // whether that frame's flush presented
	reported  uint64        // the last input a Batch or an Idle answered
}

// runApp connects to the viewer, completes the v6 handshake, sets up the remote driver, and runs
// the event loop.
func (r *remoteUI) runApp(app App, options *RunOptions) error {
	u := r.u
	c, err := remote.Dial(r.path)
	if err != nil {
		return fmt.Errorf("ggwd: no remote viewer at %s (%s): %w", r.path, remote.EnvSocket, err)
	}
	r.conn = c
	defer c.Close()

	m, err := c.Receive()
	if err != nil {
		return fmt.Errorf("ggwd: the remote viewer at %s: %w", r.path, err)
	}
	welcome, ok := m.(*remote.Welcome)
	if !ok {
		return fmt.Errorf("ggwd: the remote viewer at %s began with a %T, not a Welcome", r.path, m)
	}
	if welcome.Version < remote.MinVersion || welcome.Version > remote.Version {
		return fmt.Errorf("ggwd: the remote viewer speaks protocol version %d; this app speaks %d..%d", welcome.Version, remote.MinVersion, remote.Version)
	}
	r.protoVersion = welcome.Version
	c.SetVersion(r.protoVersion)
	var info ggfxremote.Info
	if err := info.UnmarshalBinary(welcome.Driver); err != nil {
		return fmt.Errorf("ggwd: the remote viewer's driver: %w", err)
	}
	if err := c.Send(&remote.Hello{Version: r.protoVersion, PID: os.Getpid()}); err != nil {
		return err
	}

	// Protocol v6 handshake: right after Hello, the viewer sends initial Monitors and
	// SystemColorMode (in either order) so AppendMonitors and SystemColorMode are populated
	// synchronously before StartEvent runs.
	var gotMonitors, gotColorMode bool
	for !gotMonitors || !gotColorMode {
		hm, err := c.Receive()
		if err != nil {
			return fmt.Errorf("ggwd: the remote viewer at %s during handshake: %w", r.path, err)
		}
		switch hm := hm.(type) {
		case *remote.Monitors:
			if gotMonitors {
				return fmt.Errorf("ggwd: the remote viewer at %s sent duplicate handshake Monitors", r.path)
			}
			gotMonitors = true
			r.applyMonitors(hm, false)
		case *remote.SystemColorMode:
			if gotColorMode {
				return fmt.Errorf("ggwd: the remote viewer at %s sent duplicate handshake SystemColorMode", r.path)
			}
			gotColorMode = true
			r.applySystemColorMode(hm, false)
		default:
			return fmt.Errorf("ggwd: the remote viewer at %s sent %T during handshake, want Monitors or SystemColorMode", r.path, hm)
		}
	}

	r.mu.Lock()
	r.connReady = true
	r.mu.Unlock()
	if err := ggfxremote.Install(info, remoteTransport{r}); err != nil {
		return err
	}
	colormode.SetOverride(r.colorMode)
	defer r.releaseSharedMemory()

	u.startApp(app, options)
	// As on the desktop, the main thread serves calls that must run there, and the loop has a
	// goroutine of its own.
	mt := thread.NewOSThread()
	u.mainThread = mt
	ctx, cancel := stdcontext.WithCancel(stdcontext.Background())
	defer cancel()
	var wg errgroup.Group
	wg.Go(func() (err error) {
		defer cancel()
		defer func() {
			if termErr := host.Terminate(); termErr != nil {
				err = errors.Join(err, termErr)
			}
		}()
		var initErr error
		if callErr := mt.Call(func() {
			initErr = host.Init(&host.Options{MainThread: func(f func()) { _ = mt.Call(f) }})
		}); callErr != nil {
			return callErr
		}
		if initErr != nil {
			return initErr
		}
		return r.loop(app)
	})
	_ = mt.LoopAndStop(ctx)
	return wg.Wait()
}

func (r *remoteUI) releaseSharedMemory() {
	if r.shmBytes != nil {
		_ = remote.Unmap(r.shmBytes)
		r.shmBytes = nil
	}
	if r.shm != nil {
		_ = r.shm.Close()
		r.shm = nil
	}
}

// loop runs the app's events and frames until all windows close or the viewer goes away.
func (r *remoteUI) loop(app App) (err error) {
	u := r.u
	u.setRunning(true)
	defer func() {
		if errors.Is(err, remote.ErrViewerGone) {
			// Ensure every open window receives ClosedEvent regardless of which call
			// (read, frame, Idle, Flush) observed the viewer disconnect first.
			_ = u.dispatchEvents()
		} else if errors.Is(err, RegularTermination) && !r.isGone() {
			// When the app returns RegularTermination directly (e.g. ggui's App.Close,
			// App.Quit, or last-window CloseEvent), dispose any remaining surfaces and
			// ship remote.Closed if drainCloses has not already done so.
			r.finishTermination()
		}
		u.setRunning(false)
		if termErr := host.Terminate(); termErr != nil {
			err = errors.Join(err, termErr)
		}
		u.setTerminated()
	}()
	go r.read()

	if err := app.HandleEvent(StartEvent{}); err != nil {
		return err
	}
	if r.eventsPending() {
		if err := u.dispatchEvents(); err != nil {
			return err
		}
	}
	if allClosed, err := r.drainCloses(); err != nil {
		return err
	} else if allClosed || !r.hasOpenWindows() {
		if err := u.dispatchEvents(); err != nil {
			return err
		}
		if r.isGone() {
			return remote.ErrViewerGone
		}
		return RegularTermination
	}
	for {
		for !r.eventsPending() && !r.menuActionsPending() && !r.closesPending() &&
			!r.frameReady() && !r.minimizedFramePending() && !r.idleReady() &&
			!r.ended() && !u.backgroundFrame.Load() {
			<-r.wake
		}
		if err := u.error(); err != nil {
			return err
		}
		advanceTick()
		if err := hook.RunBeforeUpdateHooks(); err != nil {
			return err
		}
		input := r.lastInput.Load()
		r.input.Store(input)
		if err := u.dispatchEvents(); err != nil {
			return err
		}
		r.dispatchMenuActions()
		if r.eventsPending() {
			// Deliver any ClosedEvent (or other event) queued by menu/tray actions before
			// drainCloses decides whether all windows have closed.
			if err := u.dispatchEvents(); err != nil {
				return err
			}
		}
		if allClosed, err := r.drainCloses(); err != nil {
			return err
		} else if allClosed || r.ended() {
			// Deliver any ClosedEvent queued by closing windows or viewer disconnect.
			if err := u.dispatchEvents(); err != nil {
				return err
			}
			if r.isGone() {
				return remote.ErrViewerGone
			}
			return RegularTermination
		}
		if u.backgroundFrame.Load() {
			if err := u.runBackgroundFrame(); err != nil {
				return err
			}
			// What it drew goes to the viewer as a batch of its own unless a frame follows.
			if !r.frameReady() {
				if _, err := host.Flush(false); err != nil {
					return err
				}
			}
		}
		if err := r.handleMinimizedWindows(); err != nil {
			return err
		}
		if r.frameReady() {
			if err := r.frame(input); err != nil {
				return err
			}
		} else if !r.anyDrawableFrameWanted() && input > r.reported {
			r.reported = input
			if err := r.send(&remote.Idle{InputSeq: input}); err != nil {
				return err
			}
		}
	}
}

// finishTermination disposes any remaining window surfaces and ships a single remote.Closed
// message when the loop exits via RegularTermination before drainCloses sent Closed.
func (r *remoteUI) finishTermination() {
	r.mu.Lock()
	if r.closedSent || r.gone || !r.hadWindow {
		r.mu.Unlock()
		return
	}
	var toDispose []*remoteWindow
	var lastID uint32
	for _, w := range r.pendingCloses {
		toDispose = append(toDispose, w)
		lastID = w.id
	}
	r.pendingCloses = nil
	for _, id := range r.winOrder {
		if w := r.wins[id]; w != nil {
			if !slices.Contains(toDispose, w) {
				toDispose = append(toDispose, w)
			}
			lastID = w.id
		}
	}
	clear(r.wins)
	r.winOrder = nil
	r.closedSent = true
	r.mu.Unlock()

	for _, w := range toDispose {
		if w.surface != nil {
			_ = w.surface.DisposeSync()
			w.surface = nil
		}
	}
	_, _ = host.Flush(false)
	if lastID == 0 {
		lastID = 1
	}
	_ = r.send(&remote.Closed{WindowID: lastID})
}

func (r *remoteUI) isGone() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gone
}

func (r *remoteUI) hasOpenWindows() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.wins) > 0
}

func (r *remoteUI) windowByID(id uint32) *remoteWindow {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.wins[id]
}

func (r *remoteUI) eventsPending() bool {
	u := r.u
	u.eventsMu.Lock()
	defer u.eventsMu.Unlock()
	return len(u.events) > 0
}

func (r *remoteUI) menuActionsPending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.menuSelected) > 0
}

func (r *remoteUI) closesPending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pendingCloses) > 0
}

func (r *remoteUI) dispatchMenuActions() {
	for {
		r.mu.Lock()
		ids := r.menuSelected
		r.menuSelected = nil
		r.mu.Unlock()
		if len(ids) == 0 {
			return
		}
		fn := r.remoteMenuHandler()
		if fn == nil {
			continue
		}
		for _, id := range ids {
			fn(id)
		}
	}
}

func (r *remoteUI) remoteMenuHandler() func(id int) {
	u := r.u
	u.remoteMenuMu.Lock()
	fn := u.remoteMenuFn
	u.remoteMenuMu.Unlock()
	return fn
}

func (r *remoteUI) takePendingRemoteMenu() *[]RemoteMenuItem {
	u := r.u
	u.remoteMenuMu.Lock()
	p := u.pendingRemoteMenu
	u.pendingRemoteMenu = nil
	u.remoteMenuMu.Unlock()
	return p
}

func (r *remoteUI) takePendingRemoteTrays() []remoteTrayOp {
	u := r.u
	u.remoteMenuMu.Lock()
	ops := u.pendingRemoteTrays
	u.pendingRemoteTrays = nil
	u.remoteMenuMu.Unlock()
	return ops
}

// ended reports whether the loop should terminate because the viewer went away or all opened
// windows have closed (with no pending closes left to flush).
func (r *remoteUI) ended() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gone {
		return true
	}
	return r.hadWindow && len(r.wins) == 0 && len(r.pendingCloses) == 0
}

// drainCloses runs on the loop goroutine outside any frame. It disposes surfaces of closed
// windows, ships opDisposeSurface before sending CloseWindow for non-final closes, and emits a
// single Closed message (without preceding CloseWindow messages) when all windows have closed.
func (r *remoteUI) drainCloses() (bool, error) {
	r.mu.Lock()
	closing := r.pendingCloses
	r.pendingCloses = nil
	if len(closing) > 0 {
		for _, w := range closing {
			delete(r.wins, w.id)
		}
		r.winOrder = slices.DeleteFunc(r.winOrder, func(id uint32) bool {
			_, ok := r.wins[id]
			return !ok
		})
	}
	remaining := len(r.wins)
	hadWindow := r.hadWindow
	gone := r.gone
	r.mu.Unlock()

	if len(closing) == 0 {
		return gone || (hadWindow && remaining == 0), nil
	}
	var disposeErr error
	for _, w := range closing {
		if w.surface != nil {
			if gone {
				w.surface.Dispose()
			} else if err := w.surface.DisposeSync(); err != nil && disposeErr == nil {
				disposeErr = err
			}
			w.surface = nil
		}
	}
	if gone {
		return true, nil
	}
	if disposeErr != nil {
		return false, disposeErr
	}
	if remaining == 0 {
		r.mu.Lock()
		alreadySent := r.closedSent
		r.closedSent = true
		r.mu.Unlock()
		if alreadySent {
			return true, nil
		}
		if _, err := host.Flush(false); err != nil {
			return true, err
		}
		lastID := closing[len(closing)-1].id
		if err := r.send(&remote.Closed{WindowID: lastID}); err != nil {
			return true, err
		}
		return true, nil
	}
	// Flush opDisposeSurface in a batch before CloseWindow so the viewer never replays a pending
	// batch for a surface whose window has already been torn down.
	if _, err := host.Flush(false); err != nil {
		return false, err
	}
	for _, w := range closing {
		if err := r.send(&remote.CloseWindow{WindowID: w.id}); err != nil {
			return false, err
		}
	}
	return false, nil
}

// anyDrawableFrameWantedLocked reports whether at least one open window with positive pixel size
// wants a frame. r.mu must be held.
func (r *remoteUI) anyDrawableFrameWantedLocked() bool {
	for _, id := range r.winOrder {
		w := r.wins[id]
		if w != nil && !w.closed.Load() && w.haveCfg && w.cfg.PixelWidth > 0 && w.cfg.PixelHeight > 0 && w.context.wantsFrame() {
			return true
		}
	}
	return false
}

func (r *remoteUI) anyDrawableFrameWanted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.anyDrawableFrameWantedLocked()
}

// minimizedFramePending reports whether any open window with zero pixel dimensions (e.g.
// minimized on Windows) has a frame request that needs to be retired so the loop does not spin.
func (r *remoteUI) minimizedFramePending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gone {
		return false
	}
	for _, id := range r.winOrder {
		w := r.wins[id]
		if w != nil && !w.closed.Load() && w.haveCfg && (w.cfg.PixelWidth <= 0 || w.cfg.PixelHeight <= 0) && w.context.wantsFrame() {
			return true
		}
	}
	return false
}

func (r *remoteUI) handleMinimizedWindows() error {
	r.mu.Lock()
	var minimized []*remoteWindow
	for _, id := range r.winOrder {
		w := r.wins[id]
		if w != nil && !w.closed.Load() && w.haveCfg && (w.cfg.PixelWidth <= 0 || w.cfg.PixelHeight <= 0) && w.context.wantsFrame() {
			w.context.frameRequested.Store(false)
			if !w.minimizedSent {
				w.minimizedSent = true
				minimized = append(minimized, w)
			}
		}
	}
	r.mu.Unlock()
	if len(minimized) == 0 {
		return nil
	}
	f, err := host.BeginFrame()
	if err != nil {
		return err
	}
	for _, w := range minimized {
		if !w.closed.Load() && w.surface != nil {
			_, _ = f.Screen(w.surface, 0, 0)
		}
	}
	if err := f.End(); err != nil {
		return err
	}
	_, err = host.Flush(false)
	return err
}

func (r *remoteUI) idleReady() bool {
	if r.lastInput.Load() <= r.reported {
		return false
	}
	return !r.anyDrawableFrameWanted()
}

// frameReady reports whether any window wants a frame that may run now. A frame runs when the
// viewer has acked every batch, so that an animation runs no faster than the viewer shows it;
// and, with one batch in flight, when there is input the batch does not answer: such a frame is
// drawn at once rather than a viewer's frame later, which would add that frame to the input's
// latency. There are never more than two batches in flight.
func (r *remoteUI) frameReady() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gone || !r.anyDrawableFrameWantedLocked() {
		return false
	}
	switch {
	case !r.busy[0] && !r.busy[1]:
		return true
	case r.busy[0] && r.busy[1]:
		return false
	}
	inFlight := r.busyInput[0]
	if r.busy[1] {
		inFlight = r.busyInput[1]
	}
	return r.lastInput.Load() > inFlight
}

// release frees the slot of batch seq, which the viewer is done with.
func (r *remoteUI) release(seq uint64) {
	r.mu.Lock()
	r.busy[seq%2] = false
	r.cond.Broadcast()
	r.mu.Unlock()
}

type readyWindow struct {
	w   *remoteWindow
	cfg remote.Config
}

// frame runs one frame across all ready open windows. Its single flush ships one batch.
func (r *remoteUI) frame(input uint64) error {
	r.mu.Lock()
	var ready []readyWindow
	for _, id := range r.winOrder {
		w := r.wins[id]
		if w != nil && !w.closed.Load() && w.haveCfg && w.cfg.PixelWidth > 0 && w.cfg.PixelHeight > 0 && w.context.wantsFrame() {
			w.context.frameRequested.Store(false)
			ready = append(ready, readyWindow{w: w, cfg: w.cfg})
		}
	}
	r.mu.Unlock()
	if len(ready) == 0 {
		if input > r.reported {
			r.reported = input
			return r.send(&remote.Idle{InputSeq: input})
		}
		return nil
	}

	f, err := host.BeginFrame()
	if err != nil {
		return err
	}
	r.input.Store(input)
	r.presented = false
	var anyOK bool
	var herr error
	for _, item := range ready {
		if item.w.closed.Load() || item.w.surface == nil {
			continue
		}
		screen, ok := f.Screen(item.w.surface, max(0, item.cfg.PixelWidth), max(0, item.cfg.PixelHeight))
		if ok {
			anyOK = true
			herr = r.u.app.HandleEvent(FrameEvent{
				Window:    item.w,
				Screen:    screen,
				Scale:     item.cfg.Scale,
				Kept:      item.w.surface.Kept(),
				SetDamage: item.w.surface.SetDamage,
			})
			if herr != nil {
				break
			}
		}
	}
	if err := f.End(); err != nil {
		return err
	}
	if herr != nil {
		return herr
	}
	if _, err := host.Flush(anyOK); err != nil {
		return err
	}
	if !r.presented && input > r.reported {
		r.reported = input
		return r.send(&remote.Idle{InputSeq: input})
	}
	return nil
}

// send sends m, and treats a viewer gone as the error that ends the loop.
func (r *remoteUI) send(m remote.Message) error {
	if err := r.conn.Send(m); err != nil {
		r.lost()
		return remote.ErrViewerGone
	}
	return nil
}

// read receives the viewer's messages until the connection ends.
func (r *remoteUI) read() {
	u := r.u
	for {
		m, err := r.conn.Receive()
		if err != nil {
			r.lost()
			return
		}
		switch m := m.(type) {
		case *remote.Config:
			r.configure(m)
		case *remote.Monitors:
			r.applyMonitors(m, true)
		case *remote.SystemColorMode:
			r.applySystemColorMode(m, true)
		case *remote.Input:
			if w := r.windowByID(m.WindowID); w != nil && !w.closed.Load() {
				w.noteRemoteInput(m)
				if ev := inputEvent(w, m); ev != nil {
					u.pushEvent(ev)
				}
			}
			// Always advance lastInput (after pushEvent) so stale input for a just-closed window
			// still gets answered by Idle or the next Batch rather than stalling the viewer.
			r.lastInput.Store(m.Seq)
		case *remote.Close:
			if w := r.windowByID(m.WindowID); w != nil && !w.closed.Load() {
				u.pushEvent(CloseEvent{Window: w})
			}
		case *remote.Ack:
			r.release(m.Seq)
		case *remote.Pixels:
			r.release(m.Seq)
			r.pixels <- m
		case *remote.ClipboardText:
			r.clipboardM.Lock()
			if ch := r.clipboardWait[m.Seq]; ch != nil {
				ch <- m
				delete(r.clipboardWait, m.Seq)
			}
			r.clipboardM.Unlock()
		case *remote.MenuSelected:
			r.mu.Lock()
			r.menuSelected = append(r.menuSelected, m.ID)
			r.mu.Unlock()
		case *remote.AppEvent:
			switch m.Kind {
			case remote.AppEventQuit:
				u.pushEvent(QuitEvent{})
			case remote.AppEventReopen:
				u.pushEvent(ReopenEvent{})
			}
		default:
			u.setError(fmt.Errorf("ggwd: the remote viewer sent a %T, which a viewer does not", m))
		}
		r.wakeLoop()
	}
}

// lost ends all open windows when the viewer goes away: each open window gets its ClosedEvent,
// and the loop ends with ErrViewerGone.
func (r *remoteUI) lost() {
	r.mu.Lock()
	first := !r.gone
	r.gone = true
	r.cond.Broadcast()
	var open []*remoteWindow
	for _, id := range r.winOrder {
		if w := r.wins[id]; w != nil && w.committed {
			open = append(open, w)
		}
	}
	r.mu.Unlock()
	if !first {
		return
	}
	select {
	case r.pixels <- &remote.Pixels{Err: remote.ErrViewerGone.Error()}:
	default:
	}
	r.clipboardM.Lock()
	for seq, ch := range r.clipboardWait {
		close(ch)
		delete(r.clipboardWait, seq)
	}
	r.clipboardM.Unlock()
	for _, w := range open {
		if w.closed.CompareAndSwap(false, true) {
			r.u.pushEvent(ClosedEvent{Window: w})
		}
	}
	r.wakeLoop()
}

// applyMonitors updates the app's monitor snapshot and any per-window monitor assignments
// atomically, pushing one MonitorEvent when the connected monitor list changed after handshake.
func (r *remoteUI) applyMonitors(m *remote.Monitors, emitEvent bool) {
	snaps := make([]*Monitor, len(m.Monitors))
	for i, rm := range m.Monitors {
		snaps[i] = &Monitor{virtual: remoteMonitorSnapshot{m: rm}}
	}
	rawCopy := slices.Clone(m.Monitors)

	r.mu.Lock()
	changed := r.monitorsInitialized && !slices.Equal(r.rawMonitors, rawCopy)
	r.monitors = snaps
	r.rawMonitors = rawCopy
	r.monitorsInitialized = true
	for _, wm := range m.WindowMonitors {
		if w := r.wins[wm.WindowID]; w != nil {
			w.cfg.MonitorID = wm.MonitorID
		}
	}
	r.mu.Unlock()

	if emitEvent && changed {
		r.u.pushEvent(MonitorEvent{})
	}
}

func (r *remoteUI) applySystemColorMode(m *remote.SystemColorMode, emitEvent bool) {
	next := colormode.ColorMode(m.Mode)
	r.mu.Lock()
	old, had := r.colorModeVal, r.haveColorMode
	r.colorModeVal, r.haveColorMode = next, true
	r.mu.Unlock()
	if emitEvent && had && old != next {
		r.u.pushEvent(SystemColorModeEvent{Mode: next})
	}
}

// configure takes one viewer window as it is now, and tells the app what changed.
func (r *remoteUI) configure(c *remote.Config) {
	u := r.u
	r.mu.Lock()
	w := r.wins[c.WindowID]
	if w == nil || w.closed.Load() {
		r.mu.Unlock()
		return
	}
	old, had := w.cfg, w.haveCfg
	w.cfg, w.haveCfg = *c, true
	if c.PixelWidth > 0 && c.PixelHeight > 0 {
		w.minimizedSent = false
	}
	if !r.haveColorMode && c.ColorMode != 0 {
		r.colorModeVal = colormode.ColorMode(c.ColorMode)
	}
	r.mu.Unlock()

	if !had || old.Width != c.Width || old.Height != c.Height || old.Scale != c.Scale ||
		old.PixelWidth != c.PixelWidth || old.PixelHeight != c.PixelHeight {
		u.pushEvent(ResizeEvent{Window: w, Width: c.Width, Height: c.Height, Scale: c.Scale})
	}
	if !had || old.X != c.X || old.Y != c.Y {
		u.pushEvent(MoveEvent{Window: w, X: c.X, Y: c.Y})
	}
	if !had || old.Focused != c.Focused {
		u.pushEvent(FocusEvent{Window: w, Focused: c.Focused})
	}
	if (had && old.State != c.State) || (!had && c.State != 0) {
		u.pushEvent(WindowStateEvent{Window: w, State: WindowState(c.State)})
	}
	w.context.requestFrame()
}

func (r *remoteUI) colorMode() colormode.ColorMode {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.colorModeVal
}

// remoteTransport is ggfx's transport to the viewer: the batches go through the shared memory,
// one at a time.
type remoteTransport struct{ r *remoteUI }

func (t remoteTransport) Send(batch []byte, present bool) error {
	r := t.r
	if err := r.ship(batch, present, nil); err != nil {
		return err
	}
	if present {
		r.presented = true
		r.reported = r.input.Load()
	}
	return nil
}

func (t remoteTransport) ReadPixels(batch []byte, id uint32, regions []image.Rectangle, dsts [][]byte) error {
	r := t.r
	if err := r.ship(batch, false, &remote.ReadRequest{Image: id, Regions: regions}); err != nil {
		return err
	}
	p := <-r.pixels
	if p.Err != "" {
		return fmt.Errorf("ggwd: the remote viewer read no pixels: %s", p.Err)
	}
	if len(p.Pixels) != len(dsts) {
		return errors.New("ggwd: the remote viewer read pixels of other regions")
	}
	for k, d := range dsts {
		if len(p.Pixels[k]) != len(d) {
			return errors.New("ggwd: the remote viewer read pixels of other regions")
		}
		copy(d, p.Pixels[k])
	}
	return nil
}

// ship puts batch in its slot of the shared memory once the viewer is done with the batch there
// before, and tells the viewer. Batch n goes to slot n%2. It runs on the render thread.
func (r *remoteUI) ship(batch []byte, present bool, read *remote.ReadRequest) error {
	seq := r.seq + 1
	slot := seq % 2
	grow := len(batch) > len(r.shmBytes)/2

	r.mu.Lock()
	// A larger file replaces the one the viewer may still read: it waits for both slots.
	for !r.gone && (r.busy[slot] || grow && r.busy[1-slot]) {
		r.cond.Wait()
	}
	if r.gone {
		r.mu.Unlock()
		return remote.ErrViewerGone
	}
	inputSeq := r.input.Load()
	r.busy[slot], r.busyInput[slot] = true, inputSeq
	r.mu.Unlock()

	if grow {
		r.releaseSharedMemory()
		shm, b, err := remote.NewSharedMemory(2 * max(2*len(batch), 4<<20))
		if err != nil {
			return err
		}
		r.shm, r.shmBytes = shm, b
		if err := r.send(shm); err != nil {
			return err
		}
	}
	size := len(r.shmBytes) / 2
	offset := int(slot) * size
	copy(r.shmBytes[offset:offset+size], batch)
	r.seq = seq
	return r.send(&remote.Batch{
		Seq:      seq,
		InputSeq: inputSeq,
		Present:  present,
		Offset:   int64(offset),
		Length:   int64(len(batch)),
		Read:     read,
	})
}

func (r *remoteUI) allocWindowIDLocked() uint32 {
	for {
		r.nextWinID++
		if r.nextWinID == 0 {
			r.nextWinID = 1
		}
		if _, exists := r.wins[r.nextWinID]; !exists {
			return r.nextWinID
		}
	}
}

func (r *remoteUI) newWindow(o *WindowOptions, handle any) (AppWindow, error) {
	u := r.u
	if u.app == nil || !u.isRunning() {
		return nil, errors.New("ui: NewWindow can be called only while RunApp runs")
	}
	var monitorID string
	if o.Monitor != nil {
		monitorID = o.Monitor.ID()
	}

	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		return nil, remote.ErrViewerGone
	}
	id := r.allocWindowIDLocked()
	r.mu.Unlock()

	var surf *host.Surface
	var err error
	if callErr := u.mainThread.Call(func() {
		surf, err = host.NewSurface(host.RemoteTarget{ID: id}, false)
	}); callErr != nil {
		return nil, callErr
	}
	if err != nil {
		return nil, err
	}

	width, height := o.Width, o.Height
	if width <= 0 || height <= 0 {
		width, height = 640, 480
	}
	limit := func(v int) float64 {
		if v <= 0 {
			return -1
		}
		return float64(v)
	}
	w := &remoteWindow{
		id:                 id,
		r:                  r,
		handle:             handle,
		surface:            surf,
		requestedMonitorID: monitorID,
	}
	w.context = newEventContext(u.app, w)
	w.fallbackMonitor = &Monitor{virtual: remoteFallbackMonitor{w: w}}
	w.options = remote.OpenWindow{
		WindowID:         id,
		Identity:         o.Identity,
		MonitorID:        monitorID,
		Title:            o.Title,
		Width:            float64(width),
		Height:           float64(height),
		PositionSet:      o.PositionSet,
		X:                float64(o.X),
		Y:                float64(o.Y),
		Resizable:        o.Resizable,
		MinWidth:         limit(o.MinWidth),
		MinHeight:        limit(o.MinHeight),
		MaxWidth:         limit(o.MaxWidth),
		MaxHeight:        limit(o.MaxHeight),
		Decorated:        o.Decorated,
		Floating:         o.Floating,
		Hidden:           !o.Visible,
		Maximized:        o.Maximized,
		Unfocused:        o.Unfocused,
		TitlebarHidden:   o.TitlebarHidden,
		TrafficLightsSet: o.TrafficLightsSet,
		TrafficLightsX:   float64(o.TrafficLights.X),
		TrafficLightsY:   float64(o.TrafficLights.Y),
		Transparent:      o.Transparent,
	}
	w.textInput.WindowID = id

	// Register w in r.wins BEFORE sending OpenWindow (with committed=false so r.lost never
	// emits ClosedEvent for an uncommitted handle whose ggwd.Window.ui is still nil).
	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		surf.Dispose()
		return nil, remote.ErrViewerGone
	}
	r.wins[id] = w
	r.winOrder = append(r.winOrder, id)
	firstOpen := !r.windowOpened
	r.mu.Unlock()

	opts := w.options
	if err := r.conn.Send(&opts); err != nil {
		r.mu.Lock()
		delete(r.wins, id)
		r.winOrder = slices.DeleteFunc(r.winOrder, func(x uint32) bool { return x == id })
		r.mu.Unlock()
		surf.Dispose()
		r.lost()
		return nil, remote.ErrViewerGone
	}

	r.mu.Lock()
	w.committed = true
	r.hadWindow = true
	lostDuringOpen := r.gone
	r.mu.Unlock()
	if lostDuringOpen {
		if w.closed.CompareAndSwap(false, true) {
			u.pushEvent(ClosedEvent{Window: w})
		}
		r.wakeLoop()
		return w, nil
	}
	if firstOpen {
		// OpenWindow already succeeded, so return (w, nil) even if flushing deferred app
		// settings hits ErrViewerGone; the loop will deliver ClosedEvent and exit cleanly.
		_ = r.flushPendingAfterOpen()
	}
	return w, nil
}

// flushPendingAfterOpen marks the handshake complete and sends any app-level settings that were
// set before the first NewWindow (preferred color mode, dock icon, remote menu, trays).
func (r *remoteUI) flushPendingAfterOpen() error {
	r.appMsgM.Lock()
	defer r.appMsgM.Unlock()

	r.mu.Lock()
	if r.windowOpened {
		r.mu.Unlock()
		return nil
	}
	r.windowOpened = true
	var queued []remote.Message
	if r.pendingColorModeSet {
		queued = append(queued, &remote.SetColorMode{Mode: uint8(r.pendingColorMode)})
		r.pendingColorModeSet = false
	} else if m := r.u.PreferredColorMode(); m != colormode.Unknown {
		queued = append(queued, &remote.SetColorMode{Mode: uint8(m)})
	}
	if r.pendingDockIconSet {
		queued = append(queued, &remote.SetDockIcon{Visible: r.pendingDockIcon})
		r.pendingDockIconSet = false
	}
	if r.pendingMenu != nil {
		queued = append(queued, r.pendingMenu)
		r.pendingMenu = nil
	} else if pm := r.takePendingRemoteMenu(); pm != nil {
		queued = append(queued, &remote.SetMenu{Items: toRemoteMenuItems(*pm)})
	}
	for _, upd := range r.pendingMenuUpdates {
		queued = append(queued, upd)
	}
	r.pendingMenuUpdates = nil
	for _, op := range r.takePendingRemoteTrays() {
		if op.remove {
			queued = append(queued, &remote.RemoveTray{Key: op.key})
		} else {
			queued = append(queued, toRemoteSetTray(op.key, op.tray))
		}
	}
	queued = append(queued, r.pendingTrays...)
	r.pendingTrays = nil
	r.mu.Unlock()

	for _, msg := range queued {
		if err := r.send(msg); err != nil {
			return err
		}
	}
	return nil
}

func toRemoteMenuItems(items []RemoteMenuItem) []remote.MenuItem {
	if items == nil {
		return nil
	}
	out := make([]remote.MenuItem, len(items))
	for i := range items {
		it := &items[i]
		out[i] = remote.MenuItem{
			Title:     it.Title,
			Separator: it.Separator,
			Items:     toRemoteMenuItems(it.Items),
			ID:        it.ID,
			Key:       it.Key,
			Cmd:       it.Cmd,
			Shift:     it.Shift,
			Alt:       it.Alt,
			Ctrl:      it.Ctrl,
			Enabled:   it.Enabled,
			Checked:   it.Checked,
		}
	}
	return out
}

func (r *remoteUI) setPreferredColorMode(mode colormode.ColorMode) {
	r.appMsgM.Lock()
	defer r.appMsgM.Unlock()

	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		return
	}
	if !r.windowOpened {
		r.pendingColorModeSet = true
		r.pendingColorMode = mode
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	_ = r.send(&remote.SetColorMode{Mode: uint8(mode)})
}

func (r *remoteUI) setDockIcon(visible bool) {
	r.appMsgM.Lock()
	defer r.appMsgM.Unlock()

	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		return
	}
	if !r.windowOpened {
		r.pendingDockIconSet = true
		r.pendingDockIcon = visible
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	_ = r.send(&remote.SetDockIcon{Visible: visible})
}

func (r *remoteUI) setMenu(items []RemoteMenuItem) {
	msg := &remote.SetMenu{Items: toRemoteMenuItems(items)}
	r.appMsgM.Lock()
	defer r.appMsgM.Unlock()

	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		return
	}
	if !r.windowOpened {
		r.pendingMenu = msg
		r.pendingMenuUpdates = nil
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	_ = r.send(msg)
}

func (r *remoteUI) setMenuItemEnabled(id int, enabled bool) {
	msg := &remote.UpdateMenuItem{ID: id, SetEnabled: true, Enabled: enabled}
	r.appMsgM.Lock()
	defer r.appMsgM.Unlock()

	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		return
	}
	if !r.windowOpened {
		r.pendingMenuUpdates = append(r.pendingMenuUpdates, msg)
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	_ = r.send(msg)
}

func (r *remoteUI) setMenuItemChecked(id int, checked bool) {
	msg := &remote.UpdateMenuItem{ID: id, SetChecked: true, Checked: checked}
	r.appMsgM.Lock()
	defer r.appMsgM.Unlock()

	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		return
	}
	if !r.windowOpened {
		r.pendingMenuUpdates = append(r.pendingMenuUpdates, msg)
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	_ = r.send(msg)
}

func toRemoteSetTray(key int, tray RemoteTray) *remote.SetTray {
	var icon []byte
	if len(tray.Icon) > 0 {
		icon = append([]byte(nil), tray.Icon...)
	}
	return &remote.SetTray{
		Key:      key,
		Icon:     icon,
		Template: tray.Template,
		Title:    tray.Title,
		Tooltip:  tray.Tooltip,
		Menu:     toRemoteMenuItems(tray.Menu),
		ClickID:  tray.ClickID,
	}
}

func (r *remoteUI) setTray(key int, tray RemoteTray) {
	msg := toRemoteSetTray(key, tray)
	r.appMsgM.Lock()
	defer r.appMsgM.Unlock()

	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		return
	}
	if !r.windowOpened {
		r.pendingTrays = append(r.pendingTrays, msg)
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	_ = r.send(msg)
}

func (r *remoteUI) removeTray(key int) {
	msg := &remote.RemoveTray{Key: key}
	r.appMsgM.Lock()
	defer r.appMsgM.Unlock()

	r.mu.Lock()
	if r.gone {
		r.mu.Unlock()
		return
	}
	if !r.windowOpened {
		r.pendingTrays = append(r.pendingTrays, msg)
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	_ = r.send(msg)
}

func (r *remoteUI) wakeLoop() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *remoteUI) runOnMainThread(f func()) {
	u := r.u
	if !u.isRunning() || u.isTerminated() {
		return
	}
	if t, ok := u.mainThread.(interface{ IsCurrent() bool }); ok && t.IsCurrent() {
		f()
		return
	}
	_ = u.mainThread.Call(f)
}

func (r *remoteUI) appendMonitors(monitors []*Monitor) []*Monitor {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.monitorsInitialized {
		return append(monitors, r.monitors...)
	}
	if len(r.winOrder) > 0 {
		if w := r.wins[r.winOrder[0]]; w != nil && !w.closed.Load() {
			return append(monitors, w.fallbackMonitor)
		}
	}
	return append(monitors, r.defaultMonitor)
}

func (r *remoteUI) monitorDeviceScaleFactor() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.winOrder {
		if w := r.wins[id]; w != nil && !w.closed.Load() && w.haveCfg && w.cfg.Focused && w.cfg.Scale > 0 {
			return w.cfg.Scale
		}
	}
	if len(r.monitors) > 0 {
		return r.monitors[0].DeviceScaleFactor()
	}
	for _, id := range r.winOrder {
		if w := r.wins[id]; w != nil && !w.closed.Load() && w.haveCfg && w.cfg.Scale > 0 {
			return w.cfg.Scale
		}
	}
	return 1
}

// clipboardTimeout is how long clipboardText waits for the viewer's answer.
const clipboardTimeout = 5 * time.Second

// clipboardText asks the viewer for the text on its system's clipboard, which is the app's.
func (r *remoteUI) clipboardText() (string, error) {
	if !r.connected() {
		return "", errors.ErrUnsupported
	}
	ch := make(chan *remote.ClipboardText, 1)
	r.clipboardM.Lock()
	r.clipboardSeq++
	seq := r.clipboardSeq
	if r.clipboardWait == nil {
		r.clipboardWait = map[uint64]chan *remote.ClipboardText{}
	}
	r.clipboardWait[seq] = ch
	r.clipboardM.Unlock()
	defer func() {
		r.clipboardM.Lock()
		delete(r.clipboardWait, seq)
		r.clipboardM.Unlock()
	}()
	if err := r.send(&remote.ClipboardRequest{Seq: seq}); err != nil {
		return "", err
	}
	t := time.NewTimer(clipboardTimeout)
	defer t.Stop()
	select {
	case m, ok := <-ch:
		if !ok {
			return "", remote.ErrViewerGone
		}
		if !m.OK {
			return "", errors.New("ggwd: the remote viewer could not read the clipboard")
		}
		return m.Text, nil
	case <-t.C:
		return "", errors.New("ggwd: the remote viewer did not answer for the clipboard")
	}
}

// setClipboardText asks the viewer to put text on its system's clipboard.
func (r *remoteUI) setClipboardText(text string) error {
	if !r.connected() {
		return errors.ErrUnsupported
	}
	return r.send(&remote.SetClipboard{Text: text})
}

// connected reports whether the app talks to its viewer: from handshake completion on, until it goes.
func (r *remoteUI) connected() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.connReady && !r.gone
}

// remoteMonitorSnapshot is an immutable virtualMonitorSource populated from a remote.Monitor.
type remoteMonitorSnapshot struct {
	m remote.Monitor
}

func (s remoteMonitorSnapshot) id() string                   { return s.m.ID }
func (s remoteMonitorSnapshot) name() string                 { return s.m.Name }
func (s remoteMonitorSnapshot) position() (float64, float64) { return s.m.X, s.m.Y }
func (s remoteMonitorSnapshot) outsideSize() (float64, float64) {
	return s.m.Width, s.m.Height
}
func (s remoteMonitorSnapshot) workArea() (float64, float64, float64, float64) {
	return s.m.WorkX, s.m.WorkY, s.m.WorkWidth, s.m.WorkHeight
}
func (s remoteMonitorSnapshot) deviceScaleFactor() float64 {
	if s.m.Scale > 0 {
		return s.m.Scale
	}
	return 1
}
func (s remoteMonitorSnapshot) refreshRate() int { return s.m.RefreshRate }

// remoteFallbackMonitor provides per-window monitor values from w's last Config when the viewer
// has not sent a matching monitor in Monitors.
type remoteFallbackMonitor struct{ w *remoteWindow }

func (m remoteFallbackMonitor) id() string                   { return m.w.config().MonitorID }
func (m remoteFallbackMonitor) name() string                 { return "" }
func (m remoteFallbackMonitor) position() (float64, float64) { return 0, 0 }
func (m remoteFallbackMonitor) outsideSize() (float64, float64) {
	c := m.w.config()
	return c.MonitorWidth, c.MonitorHeight
}
func (m remoteFallbackMonitor) workArea() (float64, float64, float64, float64) {
	c := m.w.config()
	return 0, 0, c.MonitorWidth, c.MonitorHeight
}
func (m remoteFallbackMonitor) deviceScaleFactor() float64 {
	if s := m.w.config().Scale; s > 0 {
		return s
	}
	return 1
}
func (m remoteFallbackMonitor) refreshRate() int { return m.w.config().RefreshRate }

func modsFromRemote(m remote.Mods) KeyModifiers {
	return KeyModifiers{
		Shift: m&remote.ModShift != 0,
		Ctrl:  m&remote.ModCtrl != 0,
		Alt:   m&remote.ModAlt != 0,
		Meta:  m&remote.ModMeta != 0,
	}
}

// inputEvent returns the event of the viewer's input for w, or nil for a kind it does not know
// and for a drag or a drop whose paths make no file system.
func inputEvent(w AppWindow, in *remote.Input) Event {
	switch in.Kind {
	case remote.InputMouseMove:
		return MouseMoveEvent{Window: w, X: in.X, Y: in.Y, Modifiers: modsFromRemote(in.Mods)}
	case remote.InputMouseButton:
		return MouseButtonEvent{Window: w, Button: MouseButton(in.Button), Pressed: in.Pressed, X: in.X, Y: in.Y, Modifiers: modsFromRemote(in.Mods)}
	case remote.InputMouseEnter:
		return MouseEnterEvent{Window: w, Entered: in.Entered}
	case remote.InputScroll:
		return ScrollEvent{Window: w, X: in.X, Y: in.Y, Line: in.Line, Modifiers: modsFromRemote(in.Mods), Phase: ScrollPhase(in.Phase), Precise: in.Precise}
	case remote.InputKey:
		return KeyEvent{Window: w, Key: Key(in.Key), Pressed: in.Pressed, Repeat: in.Repeat, Modifiers: modsFromRemote(in.Mods), ConsumedByIME: in.ConsumedByIME, IMEInputSource: in.IMEInputSource}
	case remote.InputText:
		return TextEvent{Window: w, Text: in.Text, ReplacementStart: in.Start, ReplacementEnd: in.End,
			HasReplacement: in.HasReplacement, ReplacedText: in.ReplacedText, Passthrough: in.Passthrough, Seq: in.IMESeq}
	case remote.InputComposition:
		return CompositionEvent{Window: w, Text: in.Text, Start: in.Start, End: in.End,
			ReplacementStart: in.ReplStart, ReplacementEnd: in.ReplEnd, HasReplacement: in.HasReplacement, ReplacedText: in.ReplacedText, Done: in.Done, Seq: in.IMESeq}
	case remote.InputDrag:
		var files fs.FS
		if len(in.Paths) > 0 {
			v, err := file.NewVirtualFS(in.Paths)
			if err != nil {
				return nil
			}
			files = v
		}
		return DragEvent{Window: w, Phase: in.Phase, X: in.X, Y: in.Y, Files: files}
	case remote.InputDrop:
		v, err := file.NewVirtualFS(in.Paths)
		if err != nil {
			return nil
		}
		return DropEvent{Window: w, Files: v}
	}
	return nil
}
