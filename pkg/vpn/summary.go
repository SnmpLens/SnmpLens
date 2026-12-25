package vpn

import (
	"cmp"
	"net/netip"
	"slices"
	"time"
)

// Summary is what a device says of its tunnels in short: enough to draw them on
// a map, and to keep with the rest of what the device was last seen as.
type Summary struct {
	// Family is whose MIB the device answers with, "" for one that has none.
	Family string `json:"family,omitempty"`
	Lines  []Line `json:"lines,omitempty"`
	// More says that there are lines beyond maxLines.
	More bool `json:"more,omitempty"`
}

// Line is the tunnels a device has with one other end, under one name.
type Line struct {
	Name       string     `json:"name,omitempty"`
	Dialup     bool       `json:"dialup,omitempty"`
	Local      netip.Addr `json:"local,omitzero"`
	Remote     netip.Addr `json:"remote,omitzero"`
	RemoteName string     `json:"remoteName,omitempty"`
	// Selectors are the networks they carry, the first maxSelectors of them.
	Selectors []Selector `json:"selectors,omitempty"`
	// Tunnels is how many there are, phase 2, Up and Down how many of them say
	// so. Without any, the two ends have only agreed on keys.
	Tunnels int `json:"tunnels,omitempty"`
	Up      int `json:"up,omitempty"`
	Down    int `json:"down,omitempty"`
	// Active is for how long the oldest has been there, in seconds, -1 when it
	// is not said.
	Active int64 `json:"active"`
	// In and Out are the octets they carried together, nil when one of them does
	// not say.
	In  *uint64 `json:"in,omitempty"`
	Out *uint64 `json:"out,omitempty"`
	// Gone is since when the device no longer lists it: a make that lists a
	// tunnel only while it is up says so of one that fell, and of one nobody
	// needed any more.
	Gone time.Time `json:"gone,omitzero"`
}

// Health is how the tunnels of a line, or between two devices, are.
type Health int

const (
	Untold   Health = iota // up or down, nobody says
	Works                  // all of them are up
	Partly                 // some are up, or one end says so and not the other
	Stopped                // all of them are down
	Unlisted               // they are no longer listed
)

const (
	maxLines     = 2000
	maxSelectors = 64
	// goneKept is how long a tunnel that is no longer listed is remembered.
	goneKept = 7 * 24 * time.Hour
)

// Health is how the line's tunnels are. Somebody who dialled in is there for as
// long as the row is.
func (l *Line) Health() Health {
	switch {
	case !l.Gone.IsZero():
		return Unlisted
	case l.Dialup:
		return Works
	case l.Up+l.Down == 0:
		return Untold
	case l.Down == 0:
		return Works
	case l.Down == l.Tunnels:
		return Stopped
	}
	return Partly
}

// Carries says whether the line's tunnels take an address, and named that one of
// them does so by a network of its own: a tunnel for every address there is
// takes what the routing table gives it. A site whose own network is part of the
// one at the other end, as a branch's of the whole company's, keeps its own
// addresses.
func (l *Line) Carries(a netip.Addr) (takes, named bool) {
	for _, s := range l.Selectors {
		if s.Protocol != 0 || !s.Remote.Holds(a) {
			continue
		}
		if s.Remote.All() {
			takes = true
		} else if !s.Local.Holds(a) || !s.Remote.Holds(s.Local.From) || !s.Remote.Holds(s.Local.To) {
			takes, named = true, true
		}
	}
	return takes, named
}

// Mirrors says that a line seen from the other end is this one: a pair of
// networks is the same in both, the other way round. Two that are for every
// address say nothing.
func (l *Line) Mirrors(o *Line) bool {
	for _, s := range l.Selectors {
		if s.Local.All() || s.Remote.All() || !s.Local.From.IsValid() || !s.Remote.From.IsValid() {
			continue
		}
		if slices.ContainsFunc(o.Selectors, func(t Selector) bool { return t.Local == s.Remote && t.Remote == s.Local }) {
			return true
		}
	}
	return false
}

// OfClient says that a line is a person's computer, and not a site: what it is
// given is one address, which is not the one it called from. Such a line ends
// when its person leaves, which is nothing to remember.
func (l *Line) OfClient() bool {
	return l.Dialup || len(l.Selectors) > 0 && !slices.ContainsFunc(l.Selectors, func(s Selector) bool {
		return s.Remote.From != s.Remote.To || s.Remote.From == l.Remote
	})
}

// Key tells a line from the others of its device.
func (l *Line) Key() string {
	far := l.RemoteName
	if l.Remote.IsValid() {
		far = l.Remote.String()
	}
	if l.Dialup {
		return "d|" + l.Name + "|" + far
	}
	return "t|" + l.Name + "|" + far
}

// Summary is the table in short, a line for each other end.
func (t *Table) Summary() *Summary {
	s := &Summary{Family: t.Family, More: t.More}
	at := map[string]int{}
	// The rows that have no tunnel under them come last: an IKE SA is only told
	// of for itself when nothing goes through it.
	for _, kind := range []Kind{Tunnel, IKE} {
		for i := range t.Entries {
			e := &t.Entries[i]
			if e.Kind != kind {
				continue
			}
			l := Line{Name: e.Name, Dialup: e.Dialup, Local: e.Local, Remote: e.Remote, RemoteName: e.RemoteName, Active: e.Active}
			if p := t.Entry(e.Parent); p != nil {
				l.RemoteName = cmp.Or(l.RemoteName, p.RemoteName)
			}
			key := l.Key()
			j, known := at[key]
			if !known {
				if len(s.Lines) == maxLines {
					s.More = true
					continue
				}
				j = len(s.Lines)
				at[key] = j
				s.Lines = append(s.Lines, l)
			}
			was := &s.Lines[j]
			if kind == IKE {
				was.RemoteName = cmp.Or(was.RemoteName, e.RemoteName)
				continue
			}
			was.add(e, !known)
		}
	}
	return s
}

// add counts a tunnel in its line.
func (l *Line) add(e *Entry, first bool) {
	l.Tunnels++
	switch e.State {
	case Up:
		l.Up++
	case Down:
		l.Down++
	}
	l.Active = max(l.Active, e.Active)
	l.In, l.Out = sum(l.In, e.In, first), sum(l.Out, e.Out, first)
	for _, s := range e.Selectors {
		if len(l.Selectors) < maxSelectors && !slices.Contains(l.Selectors, s) {
			l.Selectors = append(l.Selectors, s)
		}
	}
}

// sum adds a count to the others, unknown as soon as one is.
func sum(all, n *uint64, first bool) *uint64 {
	if n == nil || all == nil && !first {
		return nil
	}
	total := *n
	if all != nil {
		total += *all
	}
	return &total
}

// Since remembers the tunnels the device listed before and no longer does, for a
// make that lists them only while they are up.
func (s *Summary) Since(before *Summary, now time.Time) {
	if before == nil || before.Family != s.Family || s.More ||
		!slices.ContainsFunc(Families, func(f Family) bool { return f.Name == s.Family && f.UpOnly }) {
		return
	}
	there := map[string]bool{}
	for i := range s.Lines {
		there[s.Lines[i].Key()] = true
	}
	for _, l := range before.Lines {
		if there[l.Key()] || l.OfClient() || l.Tunnels == 0 || len(s.Lines) == maxLines {
			continue
		}
		if l.Gone.IsZero() {
			l.Gone = now
		}
		if now.Sub(l.Gone) < goneKept {
			s.Lines = append(s.Lines, l)
		}
	}
}

// Rate is what goes through a line, in bits per second.
type Rate struct{ In, Out float64 }

// Rates are those of the lines, by their Key, from the reading before. One whose
// tunnels are not as many as they were is left out: what it carried is the sum of
// others.
func (s *Summary) Rates(before *Summary, took time.Duration) map[string]Rate {
	if before == nil || took <= 0 {
		return nil
	}
	was := make(map[string]*Line, len(before.Lines))
	for i := range before.Lines {
		was[before.Lines[i].Key()] = &before.Lines[i]
	}
	out := map[string]Rate{}
	for i := range s.Lines {
		l := &s.Lines[i]
		b := was[l.Key()]
		if b == nil || b.Tunnels != l.Tunnels || !l.Gone.IsZero() || !b.Gone.IsZero() || l.In == nil || l.Out == nil || b.In == nil || b.Out == nil {
			continue
		}
		// New keys may begin their counters again.
		if *l.In < *b.In || *l.Out < *b.Out {
			continue
		}
		out[l.Key()] = Rate{In: float64(*l.In-*b.In) * 8 / took.Seconds(), Out: float64(*l.Out-*b.Out) * 8 / took.Seconds()}
	}
	return out
}
