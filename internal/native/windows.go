package native

import (
	"slices"
	"sync"

	"gioui.org/io/system"
)

// The window comes and goes; the application stays. In background mode,
// closing the window ends the window and not the application, as the
// webview's close hides it: Gio cannot hide a window, and Wayland has no such
// thing. The tray's "Open SnmpLens", or a hidden start that finds no tray,
// opens a new one over the same state.

// gioWindow is what windows asks of Gio's window.
type gioWindow interface {
	Perform(system.Action)
	Invalidate()
}

// windows is the window as it is now — nil while the application runs with
// none — and what is asked of it from other goroutines: the tray's, the
// application's.
type windows struct {
	mu sync.Mutex
	w  gioWindow
	// others are the windows beside it (sidewindow.go).
	others   []gioWindow
	quitting bool
	// reveal asks for a window while none is open, or to quit.
	reveal chan struct{}
}

func newWindows() *windows { return &windows{reveal: make(chan struct{}, 1)} }

// set makes w the window, or none. A window opening answers whatever asked
// for one meanwhile.
func (ws *windows) set(w gioWindow) {
	ws.mu.Lock()
	ws.w = w
	ws.mu.Unlock()
	if w != nil {
		select {
		case <-ws.reveal:
		default:
		}
	}
}

func (ws *windows) current() gioWindow {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	return ws.w
}

// open says whether there is a window, this one or one beside it.
func (ws *windows) open() bool {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	return ws.w != nil || len(ws.others) > 0
}

// beside is a window beside this one that opened, or is gone.
func (ws *windows) beside(w gioWindow, there bool) {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if there {
		ws.others = append(slices.Clone(ws.others), w)
		return
	}
	ws.others = slices.DeleteFunc(slices.Clone(ws.others), func(o gioWindow) bool { return o == w })
}

// invalidate draws the windows there are again.
func (ws *windows) invalidate() {
	ws.mu.Lock()
	w, others := ws.w, ws.others
	ws.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
	for _, o := range others {
		o.Invalidate()
	}
}

func (ws *windows) perform(a system.Action) {
	if w := ws.current(); w != nil {
		w.Perform(a)
	}
}

// show raises the window, or opens one.
func (ws *windows) show() {
	if w := ws.current(); w != nil {
		w.Perform(system.ActionRaise)
		return
	}
	ws.wake()
}

// quit ends the application: closing its window, or, with none open, the
// wait for one.
func (ws *windows) quit() {
	ws.mu.Lock()
	ws.quitting = true
	w := ws.w
	ws.mu.Unlock()
	if w != nil {
		w.Perform(system.ActionClose)
		return
	}
	ws.wake()
}

func (ws *windows) wake() {
	select {
	case ws.reveal <- struct{}{}:
	default:
	}
}

func (ws *windows) leaving() bool {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	return ws.quitting
}

// run opens windows one after another until the application quits: when a
// window closes outside background mode (stay says), fails, or quit is
// asked. hidden starts with none, until one is asked for.
func (ws *windows) run(hidden bool, stay func() bool, open func() gioWindow, loop func(gioWindow) error) error {
	for {
		if hidden {
			<-ws.reveal
			if ws.leaving() {
				return nil
			}
		}
		w := open()
		ws.set(w)
		err := loop(w)
		ws.set(nil)
		if err != nil || ws.leaving() || !stay() {
			return err
		}
		hidden = true
	}
}
