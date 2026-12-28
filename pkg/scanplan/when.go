// Package scanplan is a discovery that is done again and again: when it is due, and what
// becomes of the devices it finds. It asks no device anything.
package scanplan

import (
	"errors"
	"slices"
	"time"
)

// When is when a scan is due, by the clock of the computer that does it.
type When struct {
	// Every is a number of hours, counted from midnight, one of Hours; 0 for a time of
	// the day.
	Every int `json:"every,omitempty"`
	// Day is the day of the week, 1 for Monday to 7 for Sunday, and 0 for every day.
	Day int `json:"day,omitempty"`
	// At is the time of the day, in minutes.
	At int `json:"at,omitempty"`
}

// Hours are the numbers of hours there may be between two scans: those a day is a whole
// number of, so that they fall at the same hours every day.
var Hours = []int{1, 2, 3, 4, 6, 8, 12}

// ErrWhen is a time that is none.
var ErrWhen = errors.New("this is no time to scan at")

// Check refuses one that means nothing.
func (w When) Check() error {
	switch {
	case w.Every != 0 && (!slices.Contains(Hours, w.Every) || w.Day != 0 || w.At != 0),
		w.Day < 0, w.Day > 7, w.At < 0, w.At >= 24*60:
		return ErrWhen
	}
	return nil
}

// Next is the first time after some other, in its zone. A time that a change of hour takes
// away is that much earlier or later that day, and one it gives twice is once.
func (w When) Next(after time.Time) time.Time {
	y, m, d := after.Date()
	if w.Every > 0 {
		for h := after.Hour() / w.Every * w.Every; ; h += w.Every {
			if t := time.Date(y, m, d, h, 0, 0, 0, after.Location()); t.After(after) {
				return t
			}
		}
	}
	for ; ; d++ {
		t := time.Date(y, m, d, w.At/60, w.At%60, 0, 0, after.Location())
		if t.After(after) && (w.Day == 0 || int(time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Weekday()) == w.Day%7) {
			return t
		}
	}
}

// late is how long after its time a scan may still begin when the program was not there:
// one that starts at a minute past does what was to be done on the hour.
const late = 5 * time.Minute

// countedAtMost bounds the times that are counted as missed.
const countedAtMost = 9999

// History is what was done of a plan, and when it is due.
type History struct {
	When When      `json:"when"`
	Next time.Time `json:"next"`
	// Runs are the last ones, the newest first.
	Runs []Run `json:"runs"`
}

// RunsKept is how many are kept of each plan.
const RunsKept = 30

// How a run came out.
const (
	Done    = "done"
	Stopped = "stopped"
	Failed  = "failed"
	// Skipped is for a time that came while the scan before was not over, and Missed for
	// one at which the program was not there.
	Skipped = "skipped"
	Missed  = "missed"
)

// Run is one of them, or some times at which there was none.
type Run struct {
	At   time.Time     `json:"at"`
	Took time.Duration `json:"took,omitempty"`
	How  string        `json:"how"`
	// Asked says that somebody had it done then, and Times how many there are of it when
	// it was skipped or missed.
	Asked bool `json:"asked,omitempty"`
	Times int  `json:"times,omitempty"`
	// Why is the reason of one that failed: one of the codes below, or as the system says it.
	Why string `json:"why,omitempty"`
	Counts
}

// Counts are what a scan found.
type Counts struct {
	Addresses int `json:"addresses,omitempty"`
	Answered  int `json:"answered,omitempty"`
	// Known are the devices that were targets already, New those nobody had seen, and
	// Added those of them it added by itself.
	Known int `json:"known,omitempty"`
	New   int `json:"new,omitempty"`
	Added int `json:"added,omitempty"`
	// Refused are those that are there and accepted none of the identifiers.
	Refused int `json:"refused,omitempty"`
}

// Due says whether a plan is due, and how many of its times were missed since the program
// was last there: since is when it started, or woke.
func (h *History) Due(w When, now, since time.Time) (due bool, missed Run) {
	next := w.Next(now)
	if h.When != w || h.Next.IsZero() || h.Next.After(next) { // another time, or a clock put back
		h.When, h.Next = w, next
		return false, missed
	}
	for h.Next.Before(since.Add(-late)) && missed.Times < countedAtMost {
		if missed.Times++; missed.Times == 1 {
			missed.At, missed.How = h.Next, Missed
		}
		h.Next = w.Next(h.Next.In(now.Location()))
	}
	if missed.Times == countedAtMost {
		h.Next = next
	}
	return !h.Next.After(now), missed
}

// Keep writes down a run, and sets when the next is due. The times that came while it was
// under way are not made up for: the last is given as skipped.
func (h *History) Keep(r Run, now time.Time) (skipped Run) {
	h.Note(r)
	if h.Next.IsZero() || h.Next.After(now) {
		return skipped
	}
	// The one it was for, unless somebody asked for it.
	if !r.Asked {
		h.Next = h.When.Next(h.Next.In(now.Location()))
	}
	for !h.Next.After(now) {
		if skipped.Times++; skipped.Times == 1 {
			skipped.At, skipped.How = h.Next, Skipped
		}
		h.Next = h.When.Next(h.Next.In(now.Location()))
	}
	if skipped.Times > 0 {
		h.Note(skipped)
	}
	return skipped
}

// Note writes down a run, and nothing else.
func (h *History) Note(r Run) {
	h.Runs = slices.Insert(h.Runs, 0, r)
	h.Runs = h.Runs[:min(len(h.Runs), RunsKept)]
}

// Last is the last that was done, or tried.
func (h *History) Last() (Run, bool) {
	for _, r := range h.Runs {
		if r.How != Skipped && r.How != Missed {
			return r, true
		}
	}
	return Run{}, false
}
