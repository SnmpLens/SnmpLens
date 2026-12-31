package maintenance

import (
	"slices"
	"time"
)

// Span is one time a window is: from From, and until To.
type Span struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// IsZero says that it is none.
func (s Span) IsZero() bool { return s.From.IsZero() }

// Has says that a moment is in it.
func (s Span) Has(at time.Time) bool { return !at.Before(s.From) && at.Before(s.To) }

// zone is the one its hours are of.
func (w Window) zone() *time.Location {
	if w.Zone != "" {
		if z, err := time.LoadLocation(w.Zone); err == nil {
			return z
		}
	}
	return time.Local
}

// on gives the time that begins on a day, if there is one: the hours of the first, on the
// clocks of its zone. A month that has not the day is skipped, and nothing is moved.
func (w Window) on(day time.Time, z *time.Location) (Span, bool) {
	first := w.Start.In(z)
	y, m, d := day.Date()
	fy, fm, fd := first.Date()
	// Days are compared at noon of no zone, which no change of hour moves.
	if noon(y, m, d).Before(noon(fy, fm, fd)) {
		return Span{}, false
	}
	switch w.Again {
	case Once:
		if y != fy || m != fm || d != fd {
			return Span{}, false
		}
		return Span{w.Start, w.End}, true
	case Weekly:
		if !slices.Contains(w.Days, (int(noon(y, m, d).Weekday())+6)%7+1) {
			return Span{}, false
		}
	case Monthly:
		last := noon(y, m+1, 0).Day()
		if w.Last && d != last || !w.Last && d != fd {
			return Span{}, false
		}
	}
	end := w.End.In(z)
	ey, em, ed := end.Date()
	over := int(noon(ey, em, ed).Sub(noon(fy, fm, fd)) / (24 * time.Hour))
	s := Span{
		From: time.Date(y, m, d, first.Hour(), first.Minute(), first.Second(), 0, z),
		To:   time.Date(y, m, d+over, end.Hour(), end.Minute(), end.Second(), 0, z),
	}
	if !s.To.After(s.From) { // both in the hour a change takes away
		s.To = s.From.Add(w.End.Sub(w.Start))
	}
	return s, true
}

func noon(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }

// At is the time a moment is in, if it is in one.
func (w Window) At(at time.Time) (Span, bool) {
	if w.Again == Once {
		s := Span{w.Start, w.End}
		return s, s.Has(at)
	}
	z := w.zone()
	day := at.In(z)
	for _, back := range []int{0, -1} { // one that began the day before
		y, m, d := day.Date()
		if s, ok := w.on(noon(y, m, d+back), z); ok && s.Has(at) {
			return s, true
		}
	}
	return Span{}, false
}

// farthest is how many days there may be between two times: from the 31st of January to
// the 31st of March, and some more.
const farthest = 64

// Next is the first time that begins after a moment.
func (w Window) Next(after time.Time) (Span, bool) {
	if w.Again == Once {
		return Span{w.Start, w.End}, w.Start.After(after)
	}
	z := w.zone()
	from := after
	if w.Start.After(after) {
		from = w.Start
	}
	y, m, d := from.In(z).Date()
	for i := range farthest {
		if s, ok := w.on(noon(y, m, d+i), z); ok && s.From.After(after) {
			return s, true
		}
	}
	return Span{}, false
}

// Begun are the times that began after a moment, and at another at the latest, the first
// first, atMost of them: the last ones when there are more.
func (w Window) Begun(after, until time.Time, atMost int) (out []Span) {
	for {
		s, ok := w.Next(after)
		if !ok || s.From.After(until) {
			return out
		}
		if out = append(out, s); len(out) > atMost {
			out = out[1:]
		}
		after = s.From
	}
}

// Union is how long some times are together: what two of them have in common is counted
// once.
func Union(spans []Span) (total time.Duration) {
	spans = slices.Clone(spans)
	slices.SortFunc(spans, func(a, b Span) int { return a.From.Compare(b.From) })
	var to time.Time
	for _, s := range spans {
		if s.From.Before(to) {
			s.From = to
		}
		if s.To.After(s.From) {
			total += s.To.Sub(s.From)
			to = s.To
		}
	}
	return total
}
