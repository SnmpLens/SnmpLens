// Package timewatch says whether the clock of a computer is right, and whether the time
// servers that say so go on answering, from what they answered round after round. It asks
// nothing itself and corrects nothing.
package timewatch

import (
	"slices"
	"time"
)

const (
	// Tries is how many rounds in a row something is wrong before it is told: a datagram is
	// lost now and then.
	Tries = 3
	// TryAgain is what passes between the rounds that make sure of it.
	TryAgain = time.Minute
	// late is how long after a round was due nothing is known any more.
	late = 2 * time.Minute
)

// Why a server is no use, beside what pkg/ntp says of a question nobody answered.
const (
	Unknown = "unknown" // its name has no address
	Unset   = "unset"   // it answers, and says that it does not have the time itself
	Kiss    = "kiss"    // it answers that it does not want to be asked
	Astray  = "astray"  // it gives another time than the others
)

// Config is what is watched. Nothing is when there is no server.
type Config struct {
	Servers []string      `json:"servers,omitempty"`
	Every   time.Duration `json:"every,omitempty"`
	// Most is how far the clock may be from the servers.
	Most time.Duration `json:"most,omitempty"`
}

// On says that something is watched.
func (c Config) On() bool { return len(c.Servers) > 0 }

// Same says that two ask for the same thing.
func (c Config) Same(as Config) bool {
	return slices.Equal(c.Servers, as.Servers) && (!c.On() || c.Every == as.Every && c.Most == as.Most)
}

// Answer is what a server said in a round.
type Answer struct {
	// Why is "" for a server that gave the time.
	Why string `json:"why,omitempty"`
	// Offset is how far the server is ahead of this computer, and Within how sure that is.
	Offset  time.Duration `json:"offset,omitempty"`
	Within  time.Duration `json:"within,omitempty"`
	Stratum int           `json:"stratum,omitempty"`
}

// Trouble is something that is wrong, or may be.
type Trouble struct {
	// Rounds is how many in a row said so, and Since when the first did.
	Rounds int       `json:"rounds,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	// Corr is what the alert goes by, "" while nobody was told.
	Corr string `json:"corr,omitempty"`
}

// Told says that there is an alert about it.
func (t Trouble) Told() bool { return t.Corr != "" }

func (t *Trouble) again(at time.Time) {
	if t.Rounds == 0 {
		t.Since = at
	}
	t.Rounds++
}

// Server is how one stands.
type Server struct {
	Name string `json:"name"`
	// Answer is its last, and At when it last gave a time to be believed.
	Answer
	At time.Time `json:"at,omitzero"`
	Trouble
}

// State is all of it, as it is kept between two runs.
type State struct {
	Config
	// At is when the servers were last asked, and Due when they are next.
	At      time.Time `json:"at,omitzero"`
	Due     time.Time `json:"due,omitzero"`
	Watched []Server  `json:"watched,omitempty"`
	// By is the server the clock was last compared with, "" when none was to be believed,
	// and Offset how far that one is ahead.
	By     string        `json:"by,omitempty"`
	Offset time.Duration `json:"offset,omitempty"`
	Within time.Duration `json:"within,omitempty"`
	// Clock is the clock being too far, and None no server giving the time any more.
	Clock Trouble `json:"clock,omitzero"`
	None  Trouble `json:"none,omitzero"`
}

// Stale says that what is known is too old to say how things are: nothing asked since, the
// program was closed or the computer asleep.
func (s *State) Stale(now time.Time) bool { return s.At.IsZero() || now.Sub(s.Due) > late }

// What happened, of a Change.
type What int

const (
	Lost      What = iota // a server is no use any more
	Back                  // it is again
	NoneLeft              // none gives the time
	SomeAgain             // one does again
	ClockOff              // the clock is too far from the servers
	ClockSet              // it is right again
	Unwatched             // an alert ends because nobody looks any more
)

// Change is something to tell.
type Change struct {
	What What
	// Server is which, or the one the clock was compared with, and Answer what it said.
	Server string
	Answer
	// Since is when it began, and Corr what ties the end to the beginning.
	Since time.Time
	Corr  string
}

// Watch has something else watched from now on. What was told of what no longer is ends.
func (s *State) Watch(c Config) []Change {
	var out []Change
	over := func(t *Trouble, server string) {
		if t.Told() {
			out = append(out, Change{What: Unwatched, Server: server, Since: t.Since, Corr: t.Corr})
		}
		*t = Trouble{}
	}
	var kept []Server
	for _, name := range c.Servers {
		i := slices.IndexFunc(s.Watched, func(w Server) bool { return w.Name == name })
		if i < 0 {
			kept = append(kept, Server{Name: name})
			continue
		}
		kept = append(kept, s.Watched[i])
	}
	for i := range s.Watched {
		if w := &s.Watched[i]; !slices.Contains(c.Servers, w.Name) {
			over(&w.Trouble, w.Name)
		}
	}
	if !c.On() {
		over(&s.Clock, "")
		over(&s.None, "")
		*s = State{}
		return out
	}
	s.Config, s.Watched = c, kept
	s.Doubt()
	return out
}

// Doubt forgets what was not told yet: the rounds before a pause say nothing of those after
// it.
func (s *State) Doubt() {
	for i := range s.Watched {
		s.Watched[i].doubt()
	}
	s.Clock.doubt()
	s.None.doubt()
}

func (t *Trouble) doubt() {
	if !t.Told() {
		*t = Trouble{}
	}
}

// Round takes what the servers said when they were asked at at, one answer a server in
// their order, and says what there is to tell. corr makes what a new alert goes by.
func (s *State) Round(at time.Time, got []Answer, corr func() string) []Change {
	var out []Change
	tell := func(t *Trouble, w What, server string, a Answer) {
		t.Corr = corr()
		out = append(out, Change{What: w, Server: server, Answer: a, Since: t.Since, Corr: t.Corr})
	}
	end := func(t *Trouble, w What, server string, a Answer) {
		if t.Told() {
			out = append(out, Change{What: w, Server: server, Answer: a, Since: t.Since, Corr: t.Corr})
		}
		*t = Trouble{}
	}

	at = at.Round(0) // by the clock on the wall: the other stops while the computer sleeps
	s.At = at
	by, off := s.judge(got)
	down := 0
	for i := range s.Watched {
		w := &s.Watched[i]
		w.Answer = got[i]
		if w.Why == "" {
			w.At = at
			end(&w.Trouble, Back, w.Name, w.Answer)
			continue
		}
		if w.again(at); w.Rounds >= Tries && w.Why != Astray {
			down++
		}
	}

	// All of them at once is one thing to tell, and most often not the servers': this
	// computer is what they have in common.
	none := down == len(s.Watched)
	switch {
	case none && !s.None.Told():
		s.None.Rounds, s.None.Since = Tries, s.Watched[0].Since
		for _, w := range s.Watched {
			if w.Since.After(s.None.Since) {
				s.None.Since = w.Since
			}
		}
		tell(&s.None, NoneLeft, "", Answer{Why: s.Watched[0].Why})
	case by >= 0:
		end(&s.None, SomeAgain, s.Watched[by].Name, got[by])
	}
	for i := range s.Watched {
		if w := &s.Watched[i]; w.Rounds >= Tries && !w.Told() && !s.None.Told() {
			tell(&w.Trouble, Lost, w.Name, w.Answer)
		}
	}

	s.By, s.Offset, s.Within = "", 0, 0
	if by >= 0 {
		s.By, s.Offset, s.Within = s.Watched[by].Name, got[by].Offset, got[by].Within
		switch {
		case off:
			if s.Clock.again(at); s.Clock.Rounds >= Tries && !s.Clock.Told() {
				tell(&s.Clock, ClockOff, s.By, got[by])
			}
		case s.Clock.Told() && got[by].Offset.Abs()-got[by].Within > s.Most*3/4:
			// Told, it ends once the clock is well within, or one that stands at the limit
			// would be told again and again.
		default:
			end(&s.Clock, ClockSet, s.By, got[by])
		}
	}

	wait := s.Every
	if s.unsure() {
		wait = min(wait, TryAgain)
	}
	s.Due = at.Add(wait)
	return out
}

// unsure says that something may be wrong, which the next rounds are to say.
func (s *State) unsure() bool {
	may := func(t Trouble) bool { return t.Rounds > 0 && t.Rounds < Tries }
	return may(s.Clock) || slices.ContainsFunc(s.Watched, func(w Server) bool { return may(w.Trouble) })
}

// judge says which server the clock is to be compared with, -1 for none, and whether it is
// off. A server that is wrong itself is marked so in got: the clock and the servers are
// each somebody who gives the time, and those that agree are believed.
//
// One server that says otherwise than another and than this computer is the one that is
// wrong. Two that agree against this computer and a third are right. Where nobody agrees
// with anybody, the clock is what is told, against the first in the person's order.
func (s *State) judge(got []Answer) (by int, off bool) {
	apart := func(a, b Answer) bool { return (a.Offset-b.Offset).Abs()-a.Within-b.Within > s.Most }
	var near, far []int
	for i, a := range got {
		switch {
		case a.Why != "":
		case apart(a, Answer{}):
			far = append(far, i)
		default:
			near = append(near, i)
		}
	}
	if len(far) == 0 {
		if len(near) == 0 {
			return -1, false
		}
		return near[0], false
	}
	var agree []int
	for _, i := range far {
		var with []int
		for _, j := range far {
			if !apart(got[i], got[j]) {
				with = append(with, j)
			}
		}
		if len(with) > len(agree) {
			agree = with
		}
	}
	believed := agree
	switch {
	case len(near) >= len(agree):
		believed = near
	case len(agree) == 1:
		return far[0], true
	default:
		off = true
	}
	for i := range got {
		if got[i].Why == "" && !slices.Contains(believed, i) {
			got[i].Why = Astray
		}
	}
	return believed[0], off
}
