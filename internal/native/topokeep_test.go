package native

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// failing is a disk that takes nothing while it is full.
type failing struct {
	windowSource
	mu    sync.Mutex
	full  bool
	tries int
	// held, when it is there, holds a write until it is closed.
	held chan struct{}
}

func (f *failing) SaveDocument(key, was, is string) error {
	f.mu.Lock()
	full, held := f.full, f.held
	if key == mapsKey {
		f.tries++
	}
	f.mu.Unlock()
	if held != nil {
		<-held
	}
	if full {
		return errors.New("no space left on device")
	}
	return f.windowSource.SaveDocument(key, was, is)
}

func (f *failing) fill(full bool) { f.mu.Lock(); f.full = full; f.mu.Unlock() }

func (f *failing) tried() int { f.mu.Lock(); defer f.mu.Unlock(); return f.tries }

// The line under the map says that what is arranged is saved. A write that fails is
// said once, tried again by itself and when it is asked, and nothing of it is lost.
func TestWhatIsArrangedIsKept(t *testing.T) {
	s, p := openLarge(t)
	s.kept()
	s.frame()
	s.wants("Saved")
	disk := &failing{windowSource: s.u.app, full: true}
	s.u.app = disk
	id := p.graph.Nodes[0].ID
	said := len(s.said)
	p.moveTo(id, topoPoint{123, 45})
	s.frame()
	s.settle("a write that fails", func() bool { return p.keeping.failed != "" })
	s.frame()
	s.wants("Not saved", "Try again")
	if p.dirtyAt.IsZero() || !p.dirtyAt.After(time.Now()) {
		t.Errorf("it is tried again at %v", p.dirtyAt)
	}
	s.push(&p.keeping.again)
	s.settle("another", func() bool { return disk.tried() == 2 && p.keeping.writing == nil })
	if got := len(s.said) - said; got != 1 {
		t.Errorf("said %d times", got)
	}
	disk.fill(false)
	p.dirtyAt = time.Now() // ten seconds later
	s.settle("the write", func() bool { return p.keeping.failed == "" && p.keeping.writing == nil })
	s.frame()
	s.wants("Saved")
	if got := s.kept().Maps[0].Spots[id]; got.X != 123 || got.Y != 45 || !got.Hand {
		t.Errorf("kept at %+v", got)
	}
}

// What was changed the moment before the window closes is written, after the write
// under way.
func TestTheLastChangeIsKept(t *testing.T) {
	s, p := openLarge(t)
	s.fromPanel(p, panelMore, &p.setup)
	s.kept()
	disk := &failing{windowSource: s.u.app, held: make(chan struct{})}
	s.u.app = disk
	p.shown().W++ // what is as it was is not written again
	p.touch(0)
	s.frame()
	if p.keeping.writing == nil {
		t.Fatal("nothing is being written")
	}
	p.name.SetText("Backbone")
	s.frame() // it waits for the name to be typed whole
	id := p.graph.Nodes[0].ID
	p.grab(id, "", true)
	p.sway.move(200, 100)
	go close(disk.held)
	s.u.keepMapsNow()
	m := readNetMaps(s.app.stateOf(mapsKey)).Maps[0]
	if m.Name != "Backbone" || !m.Spots[id].Hand || disk.tried() != 2 || !p.dirtyAt.IsZero() {
		t.Errorf("kept %q, %+v, in %d writes", m.Name, m.Spots[id], disk.tried())
	}
}
