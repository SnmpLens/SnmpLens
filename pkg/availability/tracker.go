package availability

import (
	"slices"
	"sync"
)

// Tracker makes stretches of the rounds of the sessions, as they come.
type Tracker struct {
	mu   sync.Mutex
	open map[seenBy]*Stretch
	// moved are those that are open and changed since they were last taken, and over those
	// that are not any more.
	moved map[seenBy]bool
	over  []Stretch
}

type seenBy struct{ session, target string }

// mostOver is how many stretches that are over are kept for a database that takes none.
const mostOver = 100_000

func (t *Tracker) end(k seenBy, s *Stretch) {
	t.over = append(t.over, *s)
	if n := len(t.over) - mostOver; n > 0 {
		t.over = slices.Delete(t.over, 0, n)
	}
	delete(t.open, k)
	delete(t.moved, k)
}

// Round is a round of a session, begun at a moment, and whether each device it asked
// answered. every is how long there is until the next.
func (t *Tracker) Round(session string, at, every int64, answered map[string]bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open == nil {
		t.open, t.moved = map[seenBy]*Stretch{}, map[seenBy]bool{}
	}
	for k, s := range t.open {
		if _, asked := answered[k.target]; k.session == session && !asked {
			t.stop(k, s, at, Stopped)
		}
	}
	for target, up := range answered {
		k := seenBy{session, target}
		s := t.open[k]
		// A clock put back, or a time nobody was there: it is another stretch.
		if s != nil && (at < s.To || at-s.To > Held(max(every, s.Every))) {
			t.end(k, s)
			s = nil
		}
		if s != nil {
			s.To, s.Every = at, max(s.Every, every)
			if s.Up == up {
				t.moved[k] = true
				continue
			}
			t.end(k, s)
		}
		t.open[k] = &Stretch{Target: target, Session: session, From: at, To: at, Up: up, Every: every}
		t.moved[k] = true
	}
}

func (t *Tracker) stop(k seenBy, s *Stretch, at int64, why string) {
	if at > s.To && at-s.To <= Held(s.Every) {
		s.To = at
	}
	s.Ended = why
	t.end(k, s)
}

// Stop says that a session reads nothing any more, or that none does when it is "".
func (t *Tracker) Stop(session string, at int64, why string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, s := range t.open {
		if session == "" || k.session == session {
			t.stop(k, s, at, why)
		}
	}
}

// Forget leaves out what a session found, which goes with it.
func (t *Tracker) Forget(session string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.open {
		if k.session == session {
			delete(t.open, k)
			delete(t.moved, k)
		}
	}
	t.over = slices.DeleteFunc(t.over, func(s Stretch) bool { return s.Session == session })
}

// Take is what changed since it was last asked, to be written. Back gives back what could
// not be.
func (t *Tracker) Take() []Stretch {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := t.over
	t.over = nil
	for k := range t.moved {
		out = append(out, *t.open[k])
	}
	clear(t.moved)
	return out
}

// Back gives back what was taken and could not be written.
func (t *Tracker) Back(list []Stretch) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var over []Stretch
	for _, s := range list {
		k := seenBy{s.Session, s.Target}
		if open := t.open[k]; open != nil && open.From == s.From {
			t.moved[k] = true
			continue
		}
		over = append(over, s)
	}
	t.over = append(over, t.over...)
	if n := len(t.over) - mostOver; n > 0 {
		t.over = slices.Delete(t.over, 0, n)
	}
}

// Over lays what is not written yet over what is.
func (t *Tracker) Over(written []Stretch, wanted func(target string) bool) []Stretch {
	type one struct {
		seenBy
		from int64
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	at := map[one]int{}
	lay := func(s Stretch) {
		if !wanted(s.Target) {
			return
		}
		k := one{seenBy{s.Session, s.Target}, s.From}
		if len(at) == 0 {
			for i, w := range written {
				at[one{seenBy{w.Session, w.Target}, w.From}] = i
			}
		}
		if i, ok := at[k]; ok {
			written[i] = s
			return
		}
		at[k] = len(written)
		written = append(written, s)
	}
	for _, s := range t.over {
		lay(s)
	}
	for _, s := range t.open {
		lay(*s)
	}
	return written
}
