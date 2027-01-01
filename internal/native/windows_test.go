package native

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/io/system"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/events"
)

// fakeWindow is open until it is closed, by the person or by an action.
type fakeWindow struct {
	once   sync.Once
	closed chan struct{}
	mu     sync.Mutex
	raised int
}

func newFakeWindow() *fakeWindow { return &fakeWindow{closed: make(chan struct{})} }

func (w *fakeWindow) Perform(a system.Action) {
	switch a {
	case system.ActionClose:
		w.close()
	case system.ActionRaise:
		w.mu.Lock()
		w.raised++
		w.mu.Unlock()
	}
}

func (w *fakeWindow) Invalidate() {}
func (w *fakeWindow) close()      { w.once.Do(func() { close(w.closed) }) }

// session runs ws with fake windows, handing each to the test as it opens.
type session struct {
	opened chan *fakeWindow
	done   chan error
}

func start(ws *windows, hidden bool, stay func() bool) *session {
	s := &session{opened: make(chan *fakeWindow, 4), done: make(chan error, 1)}
	go func() {
		s.done <- ws.run(hidden, stay, func() gioWindow { return newFakeWindow() }, func(w gioWindow) error {
			fw := w.(*fakeWindow)
			s.opened <- fw
			<-fw.closed
			return nil
		})
	}()
	return s
}

func (s *session) window(t *testing.T) *fakeWindow {
	t.Helper()
	select {
	case w := <-s.opened:
		return w
	case <-time.After(30 * time.Second):
		t.Fatal("no window opened")
		return nil
	}
}

func (s *session) ended(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the application did not end")
	}
}

func (s *session) running(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
		t.Fatal("the application ended")
	case w := <-s.opened:
		t.Fatalf("a window opened unasked: %v", w)
	case <-time.After(50 * time.Millisecond):
	}
}

// Outside background mode, closing the window ends the application.
func TestClosingTheWindowEndsTheApplication(t *testing.T) {
	ws := newWindows()
	s := start(ws, false, func() bool { return false })
	s.window(t).close()
	s.ended(t)
}

// In background mode it ends the window alone: the tray opens another, and
// quitting from it ends the application, with a window or without.
func TestInTheBackgroundTheWindowComesAndGoes(t *testing.T) {
	ws := newWindows()
	s := start(ws, false, func() bool { return true })
	first := s.window(t)
	ws.show()
	if first.raised != 1 {
		t.Errorf("an open window was raised %d times", first.raised)
	}
	first.close()
	s.running(t)
	if ws.current() != nil {
		t.Error("a closed window is still the window")
	}
	ws.show()
	second := s.window(t)
	ws.quit()
	<-second.closed
	s.ended(t)

	ws = newWindows()
	s = start(ws, false, func() bool { return true })
	s.window(t).close()
	s.running(t)
	ws.quit()
	s.ended(t)
}

// A hidden start opens no window until one is asked for.
func TestAHiddenStartOpensNoWindow(t *testing.T) {
	ws := newWindows()
	s := start(ws, true, func() bool { return false })
	s.running(t)
	ws.show()
	s.window(t).close()
	s.ended(t)
}

// countedHead is a header that says how often it was read, and how much of it.
type countedHead struct {
	fakeHead
	settled, counted atomic.Int32 // the settings read, then the journal counted
	traps            atomic.Bool
	unread           atomic.Int32
	// away, when there is one, is closed once the journal answers.
	away atomic.Pointer[chan struct{}]
}

func (c *countedHead) Settings() app.WindowSettings {
	c.settled.Add(1)
	return app.WindowSettings{Targets: "10.0.0.1", TrapNotifications: c.traps.Load()}
}

func (c *countedHead) EventsCounts() (events.Counts, error) {
	c.counted.Add(1)
	if away := c.away.Load(); away != nil {
		<-*away
	}
	return events.Counts{Unacked: int(c.unread.Load())}, nil
}

// With no window, what the desktop is told is read and nothing else of the header; a
// window that opens has all of it as it is then, and one beside it is a window.
func TestTheHeaderIsReadForAWindow(t *testing.T) {
	src, ws := &countedHead{}, newWindows()
	m := newModel(ws.invalidate)
	m.windowed = ws.open
	m.freshHead() // before the application has started, there is nothing to wait for
	stop := make(chan struct{})
	defer close(stop)
	go m.watchHead(src, stop)
	// again has it read twice from here: the first may have begun before.
	again := func() {
		t.Helper()
		for until, n := time.Now().Add(30*time.Second), src.settled.Load(); src.settled.Load() < n+2; time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				t.Fatal("the settings are not read again")
			}
			m.refreshHead()
		}
	}
	told := func() bool {
		m.desk.mu.Lock()
		defer m.desk.mu.Unlock()
		return m.desk.prefs.traps
	}

	src.traps.Store(true)
	src.unread.Store(3)
	again()
	again()
	if n := src.counted.Load(); n != 0 || !told() {
		t.Errorf("with no window the journal was counted %d times, and the desktop is told of traps: %v", n, told())
	}

	ws.set(newFakeWindow())
	m.freshHead()
	if h := m.headNow(); h.unacked != 3 || h.targets != 1 {
		t.Errorf("a window opens with %+v", h)
	}

	beside := newFakeWindow()
	ws.beside(beside, true)
	ws.set(nil)
	src.unread.Store(4)
	again()
	if h := m.headNow(); h.unacked != 4 {
		t.Errorf("a window beside the one closed has %d events", h.unacked)
	}

	ws.beside(beside, false)
	again()
	n := src.counted.Load()
	src.unread.Store(5)
	again()
	if src.counted.Load() != n {
		t.Error("the journal is counted with every window closed")
	}

	// One whose supervision does not answer opens all the same, and has it later.
	away := make(chan struct{})
	src.away.Store(&away)
	ws.set(newFakeWindow())
	m.freshHead()
	if h := m.headNow(); h.unacked != 4 {
		t.Errorf("before the answer, %d events", h.unacked)
	}
	src.away.Store(nil)
	close(away)
	again()
	if h := m.headNow(); h.unacked != 5 {
		t.Errorf("after the answer, %d events", h.unacked)
	}
}
