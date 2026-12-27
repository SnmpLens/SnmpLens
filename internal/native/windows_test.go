package native

import (
	"sync"
	"testing"
	"time"

	"gioui.org/io/system"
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
