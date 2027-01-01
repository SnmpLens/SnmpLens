// Package availability is how much of a time each device answered (design/availability.md).
//
// What is kept is what was seen: a session asked a device again and again, and it answered,
// or did not, from one moment to another. What became of the device is worked out when
// somebody asks, from all the sessions that read it, so it says nothing but the truth of
// what was read: a time nobody asked it anything is unknown, and counts neither way.
//
// Nothing here touches a network or a database. Every time is in milliseconds since 1970.
package availability

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"SnmpLens/pkg/maintenance"
)

// Why a session stopped saying anything of a device.
const (
	Off     = "off"     // the supervision was stopped
	Stopped = "stopped" // the session was, or does not read the device any more
)

// Stretch is a time a session found a device the same: answering, or not.
type Stretch struct {
	Target, Session string
	// From is its first round and To its last, or the one that found otherwise.
	From, To int64
	Up       bool
	// Every is how long there was between two rounds.
	Every int64
	// Ended is why nothing came after it, "" when nobody said.
	Ended string
}

// Held is how long what a round found stands while nothing else is known: three rounds, as
// on a dashboard, and never less than a minute, which a round that waits for a device that
// is down takes by itself.
func Held(every int64) int64 { return max(3*every, time.Minute.Milliseconds()) }

// Span is a time in one state.
type Span struct {
	From, To int64
	Up       bool
	// Ended is why nothing is known after it, of a span that what is unknown follows.
	Ended string
}

// Merge is what became of a device, from what each session found of it: spans in order,
// none over another, what is between two of them being unknown.
//
// A device answers when one session has its answer. It does not when one stopped having
// any, unless another goes on hearing it meanwhile, for longer than it waits between two
// rounds: that is a session with the wrong password and not a device that is down.
func Merge(list []Stretch, now int64) []Span {
	sessions := map[string][]Stretch{}
	for _, s := range list {
		if s.From <= now {
			sessions[s.Session] = append(sessions[s.Session], s)
		}
	}
	type session struct{ up, down []Stretch }
	var of []session
	for _, all := range sessions {
		slices.SortFunc(all, func(a, b Stretch) int { return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To)) })
		var s session
		for i := range all {
			a := &all[i]
			next, last := now, i+1 == len(all)
			if !last {
				next = min(next, all[i+1].From)
			}
			// What it found stands until the next round, when that one comes in time, and
			// until now when it is to come; a clock put back has the next one begin before.
			if a.To > next || next-a.To <= Held(a.Every) && !(last && a.Ended != "") {
				a.To = next
			}
			if a.To < a.From {
				continue
			}
			if a.Up {
				s.up = append(s.up, *a)
			} else {
				s.down = append(s.down, *a)
			}
		}
		of = append(of, s)
	}
	var up, down []Span
	for i, s := range of {
		for _, a := range s.up {
			up = append(up, Span{From: a.From, To: a.To, Up: true, Ended: a.Ended})
		}
		for _, d := range s.down {
			left := []Span{{From: d.From, To: d.To, Ended: d.Ended}}
			for j, other := range of {
				if i == j {
					continue
				}
				first := sort.Search(len(other.up), func(k int) bool { return other.up[k].To > d.From })
				for _, u := range other.up[first:] {
					if u.From >= d.To {
						break
					}
					// Half a round more than one: two sessions do not keep the same time.
					if min(u.To, d.To)-max(u.From, d.From) >= u.Every*3/2 {
						left = without(left, u.From, u.To)
					}
				}
			}
			down = append(down, left...)
		}
	}
	down = union(down)
	up = union(up)
	for _, d := range down {
		if d.To > d.From {
			up = without(up, d.From, d.To)
		}
	}
	out := append(up, down...)
	out = slices.DeleteFunc(out, func(s Span) bool { return s.To <= s.From })
	slices.SortFunc(out, func(a, b Span) int { return cmp.Compare(a.From, b.From) })
	return out
}

// union puts together spans that touch or cover each other. Why the last of them ended is
// why it did.
func union(list []Span) []Span {
	slices.SortFunc(list, func(a, b Span) int { return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To)) })
	var out []Span
	for _, s := range list {
		if n := len(out); n > 0 && s.From <= out[n-1].To {
			if s.To >= out[n-1].To {
				out[n-1].To, out[n-1].Ended = s.To, s.Ended
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// without takes a time out of spans that are in order.
func without(list []Span, from, to int64) []Span {
	first := sort.Search(len(list), func(i int) bool { return list[i].To > from })
	last := first
	var left []Span
	for ; last < len(list) && list[last].From < to; last++ {
		s := list[last]
		if s.From < from {
			left = append(left, Span{From: s.From, To: from, Up: s.Up})
		}
		if s.To > to {
			left = append(left, Span{From: to, To: s.To, Up: s.Up, Ended: s.Ended})
		}
	}
	if first == last {
		return list
	}
	return slices.Concat(list[:first], left, list[last:])
}

// The most a question may ask of.
const (
	MostEdges = 400
	// Kept is how long what was seen is kept, whatever becomes of the readings.
	Kept = 400 * 24 * time.Hour
	// MostListed is how many outages, and how many unknown times, one device is given.
	MostListed = 100
)

// Query asks how available some devices were.
type Query struct {
	// Edges are where the time asked for is cut, the first its beginning and the last its
	// end: whoever asks knows where their days begin.
	Edges []int64 `json:"edges"`
	// Targets are the devices, all there are when it is nil.
	Targets []string `json:"targets"`
	// Listed asks for each outage too, and each time nothing is known of.
	Listed bool `json:"listed,omitempty"`
}

// Check says whether it can be answered.
func (q Query) Check() error {
	if len(q.Edges) < 2 || len(q.Edges) > MostEdges {
		return fmt.Errorf("a time is cut in 1 to %d parts", MostEdges-1)
	}
	for i := range q.Edges[1:] {
		if q.Edges[i+1] <= q.Edges[i] {
			return fmt.Errorf("the parts of a time are in order")
		}
	}
	if q.Edges[len(q.Edges)-1]-q.Edges[0] > (Kept + 24*time.Hour).Milliseconds() {
		return fmt.Errorf("nothing is known past %d days", int(Kept.Hours()/24))
	}
	return nil
}

// Sums are how long a device was in each state. They make up the time asked for, as much
// of it as has gone by.
type Sums struct {
	Up          int64 `json:"up"`
	Down        int64 `json:"down"`
	Unknown     int64 `json:"unknown"`
	Maintenance int64 `json:"maintenance"`
	// Outages is how many times it was down, one that goes on from a part into the next
	// being in both.
	Outages int `json:"outages"`
}

// Share is how much of the time that is known it answered, in percent. There is none when
// nothing is known.
func (s Sums) Share() (float64, bool) {
	known := s.Up + s.Down
	return 100 * float64(s.Up) / float64(max(known, 1)), known > 0
}

// Measured is how much is known of the time outside its maintenances, in percent.
func (s Sums) Measured() float64 {
	eligible := s.Up + s.Down + s.Unknown
	return 100 * float64(s.Up+s.Down) / float64(max(eligible, 1))
}

// Goal is what is asked of devices, in percent.
type Goal struct {
	// Share is the least of the time they are to answer, and Measured the least of it that
	// is to be known for that to be judged.
	Share    float64 `json:"share"`
	Measured float64 `json:"measured"`
}

// What a goal makes of a device.
const (
	Below = iota // it answered less than that
	Met
	Little // too little is known
)

// Judge compares what is not rounded: 99.895 % is not 99.9 %.
func (g Goal) Judge(s Sums) int {
	share, known := s.Share()
	switch {
	case !known || s.Measured() < g.Measured:
		return Little
	case share < g.Share:
		return Below
	}
	return Met
}

// Shown is a share as it is written, with two decimals: one that is less than all of it, or
// than what is asked, is not written as if it were not.
func (g Goal) Shown(share float64) float64 {
	shown := math.Round(share*100) / 100
	for _, line := range []float64{g.Share, 100} {
		if share < line && shown >= line {
			return math.Ceil(line*100-1) / 100
		}
	}
	return shown
}

// The goal there is before anybody gives one, and the bounds of one.
var (
	DefaultGoal = Goal{Share: 99.9, Measured: 90}
	goalBounds  = Goal{Share: 1, Measured: 0}
)

// Check says whether it can be asked of a device.
func (g Goal) Check() error {
	in := func(v, least float64) bool { return v >= least && v <= 100 } // which NaN is not
	if !in(g.Share, goalBounds.Share) || !in(g.Measured, goalBounds.Measured) {
		return fmt.Errorf("a device is to answer 1 to 100 %% of the time, of which 0 to 100 %% is measured")
	}
	return nil
}

// Part is one part of the time that is not all an answer, by its place.
type Part struct {
	I int `json:"i"`
	Sums
}

// What a Listed is.
const (
	Down        = "down"
	Unknown     = "unknown"
	Maintenance = "maintenance"
)

// Listed is an outage, a time nothing is known of, or a maintenance.
type Listed struct {
	Kind string `json:"kind"`
	From int64  `json:"from"`
	To   int64  `json:"to"`
	// Counts is how much of it does, outside the maintenances and in the time asked for.
	Counts int64 `json:"counts"`
	// Goes says that it does still.
	Goes bool `json:"goes,omitempty"`
	// Why is why nothing is known: Off, Stopped, First, or "" when nobody said.
	Why string `json:"why,omitempty"`
	// Event is the one of the journal that says an outage, when there is one still, and
	// Incident the incident it is in.
	Event    string `json:"event,omitempty"`
	Incident int64  `json:"incident,omitempty"`
	// Number and Reason are a maintenance's.
	Number int64  `json:"number,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// First is why nothing is known before the device was first asked anything.
const First = "first"

// Device is how available one was.
type Device struct {
	Target string `json:"target"`
	Sums
	// Longest is its longest outage.
	Longest int64 `json:"longest"`
	// Parts are those that are not all an answer: the others are.
	Parts []Part `json:"parts"`
	// Listed is what is listed, the last first, and More how many there are beside.
	Listed []Listed `json:"listed,omitempty"`
	More   int      `json:"more,omitempty"`
}

// Part is one part of the time, whether it is among those it lists or not.
func (d Device) Part(i int, edges []int64, now int64) Sums {
	at := sort.Search(len(d.Parts), func(k int) bool { return d.Parts[k].I >= i })
	if at < len(d.Parts) && d.Parts[at].I == i {
		return d.Parts[at].Sums
	}
	return Sums{Up: max(min(edges[i+1], now)-edges[i], 0)}
}

// Answer is what a Query is answered.
type Answer struct {
	Devices []Device `json:"devices"`
	// Now is when it was, by the clock of whoever reads the devices.
	Now int64 `json:"now"`
	// Filling says that what was read before SnmpLens kept this is still being gone through.
	Filling bool `json:"filling,omitempty"`
}

// Work is how available a device was, from what its sessions found and the maintenances it
// was in. first is when it was first asked anything, 0 when that is not asked.
func Work(target string, seen []Stretch, runs []maintenance.Run, q Query, now, first int64) Device {
	d := Device{Target: target, Parts: []Part{}}
	from, to := q.Edges[0], min(q.Edges[len(q.Edges)-1], now)
	if to <= from {
		return d
	}
	spans := Merge(seen, now)
	works := worksOf(target, runs, now)
	busy := make([]Span, len(works))
	for i, w := range works {
		busy[i] = Span{From: w.From, To: w.To}
	}
	busy = union(busy)

	known := make([]Span, 0, len(spans))
	for _, s := range spans {
		known = append(known, Span{From: s.From, To: s.To})
	}
	var gaps []Span
	at, ended := from, ""
	if first > from {
		gaps = append(gaps, Span{From: from, To: min(first, to), Ended: First})
		at = first
	}
	for i, k := range known {
		if k.From > at {
			gaps = append(gaps, Span{From: at, To: k.From, Ended: ended})
		}
		if k.To > at {
			at = k.To
		}
		ended = spans[i].Ended
	}
	if at < to {
		gaps = append(gaps, Span{From: at, To: to, Ended: ended})
	}

	all := Sums{}
	parts := make([]Sums, len(q.Edges)-1)
	// count adds what a span has in each part, outside the maintenances, and is how much
	// that comes to.
	count := func(s Span, add func(into *Sums, much int64)) int64 {
		var whole int64
		in := max(sort.Search(len(q.Edges), func(i int) bool { return q.Edges[i] > s.From })-1, 0)
		for i := in; i < len(parts) && q.Edges[i] < s.To; i++ {
			a, b := max(s.From, q.Edges[i]), min(s.To, q.Edges[i+1], to)
			if b <= a {
				continue
			}
			much := b - a - overlap(busy, a, b)
			if much > 0 {
				add(&parts[i], much)
				whole += much
			}
		}
		if whole > 0 {
			add(&all, whole)
		}
		return whole
	}
	for _, s := range spans {
		if s.Up {
			count(s, func(into *Sums, much int64) { into.Up += much })
			continue
		}
		much := count(s, func(into *Sums, much int64) { into.Down += much; into.Outages++ })
		if much == 0 {
			continue
		}
		d.Longest = max(d.Longest, much)
		if q.Listed {
			d.Listed = append(d.Listed, Listed{Kind: Down, From: s.From, To: s.To, Counts: much, Goes: s.To >= now})
		}
	}
	for _, g := range gaps {
		much := count(g, func(into *Sums, much int64) { into.Unknown += much })
		if q.Listed && much > 0 {
			d.Listed = append(d.Listed, Listed{Kind: Unknown, From: g.From, To: g.To, Counts: much, Goes: g.To >= now, Why: g.Ended})
		}
	}
	for i := range parts {
		a, b := q.Edges[i], min(q.Edges[i+1], to)
		if b > a {
			parts[i].Maintenance = overlap(busy, a, b)
			all.Maintenance += parts[i].Maintenance
		}
		if p := parts[i]; p.Down+p.Unknown+p.Maintenance > 0 {
			d.Parts = append(d.Parts, Part{I: i, Sums: p})
		}
	}
	d.Sums = all
	if q.Listed {
		for _, w := range works {
			if much := min(w.To, to) - max(w.From, from); much > 0 {
				w.Counts = much
				d.Listed = append(d.Listed, w)
			}
		}
		d.cut()
	}
	return d
}

// cut puts what is listed in order, the last first, and keeps so many of each kind.
func (d *Device) cut() {
	slices.SortStableFunc(d.Listed, func(a, b Listed) int { return cmp.Or(cmp.Compare(b.From, a.From), cmp.Compare(a.Kind, b.Kind)) })
	of := map[string]int{}
	d.Listed = slices.DeleteFunc(d.Listed, func(l Listed) bool {
		of[l.Kind]++
		if of[l.Kind] > MostListed {
			d.More++
		}
		return of[l.Kind] > MostListed
	})
}

// overlap is how much of a time is in spans that are in order.
func overlap(list []Span, from, to int64) (much int64) {
	for _, s := range list[sort.Search(len(list), func(i int) bool { return list[i].To > from }):] {
		if s.From >= to {
			break
		}
		much += min(s.To, to) - max(s.From, from)
	}
	return much
}

// worksOf are the maintenances a device was in, as much of them as has gone by: those that
// are about it, and those that were to cut it off.
func worksOf(target string, runs []maintenance.Run, now int64) (out []Listed) {
	for _, r := range runs {
		from, to := r.Start.UnixMilli(), min(r.End.UnixMilli(), now)
		if to <= from {
			continue
		}
		if slices.ContainsFunc(r.Devices, func(d maintenance.Device) bool { return d.Address == target }) {
			out = append(out, Listed{Kind: Maintenance, From: from, To: to, Goes: r.End.UnixMilli() > now, Number: r.Window, Reason: r.Reason})
		}
	}
	return out
}
