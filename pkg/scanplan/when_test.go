package scanplan

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func paris(t *testing.T) *time.Location {
	t.Helper()
	z, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	return z
}

func at(t *testing.T, text string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02 15:04", text, paris(t))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestWhenAScanIsDue(t *testing.T) {
	daily, weekly := When{At: 2 * 60}, When{Day: 1, At: 23*60 + 30}
	for _, c := range []struct {
		w           When
		after, want string
	}{
		{When{Every: 1}, "2026-12-28 10:00", "2026-12-28 11:00"},
		{When{Every: 6}, "2026-12-28 10:59", "2026-12-28 12:00"},
		{When{Every: 12}, "2026-12-31 12:00", "2027-01-01 00:00"},
		{daily, "2026-12-28 01:59", "2026-12-28 02:00"},
		{daily, "2026-12-28 02:00", "2026-12-29 02:00"},
		{weekly, "2026-12-28 10:00", "2026-12-28 23:30"}, // a Monday
		{weekly, "2026-12-28 23:30", "2027-01-04 23:30"},
		{When{Day: 7, At: 0}, "2026-12-28 10:00", "2027-01-03 00:00"},
		// The hour that is twice is once, and the one there is not is not skipped.
		{When{At: 2*60 + 30}, "2026-10-24 12:00", "2026-10-25 02:30"},
		{When{At: 2*60 + 30}, "2026-10-25 02:30", "2026-10-26 02:30"},
		{When{At: 2*60 + 30}, "2027-03-28 12:00", "2027-03-29 02:30"},
	} {
		if err := c.w.Check(); err != nil {
			t.Errorf("%+v: %v", c.w, err)
		}
		if got := c.w.Next(at(t, c.after)); !got.Equal(at(t, c.want)) {
			t.Errorf("%+v after %s: %s, not %s", c.w, c.after, got, c.want)
		}
	}
	for _, w := range []When{{Every: 5}, {Every: -1}, {Every: 24}, {Every: 1, At: 3}, {Every: 2, Day: 1}, {Day: 8}, {Day: -1}, {At: -1}, {At: 1440}} {
		if w.Check() == nil {
			t.Errorf("%+v is a time", w)
		}
	}
}

// A year of any plan goes forward, a day at a time or less, changes of hour included.
func TestAYearOfScans(t *testing.T) {
	list := []When{{At: 2*60 + 30}, {At: 0}, {Day: 7, At: 2*60 + 30}}
	for _, h := range Hours {
		list = append(list, When{Every: h})
	}
	for _, w := range list {
		from := at(t, "2026-01-01 00:00")
		most := 26 * time.Hour
		switch {
		case w.Every > 0:
			most = time.Duration(w.Every+1) * time.Hour
		case w.Day > 0:
			most = 7*24*time.Hour + 2*time.Hour
		}
		n := 0
		for now := from; now.Before(from.AddDate(1, 0, 0)); n++ {
			next := w.Next(now)
			if gone := next.Sub(now); gone <= 0 || gone > most {
				t.Fatalf("%+v: %s after %s", w, next, now)
			}
			now = next
		}
		if want := map[bool]int{true: 365, false: 52}[w.Day == 0]; w.Every == 0 && (n < want || n > want+1) {
			t.Errorf("%+v is %d times a year", w, n)
		}
	}
}

func TestATimeNobodyWasThereForIsMissed(t *testing.T) {
	w := When{At: 2 * 60}
	h := &History{}
	start := at(t, "2026-12-28 10:00")
	if due, missed := h.Due(w, start, start); due || missed.Times != 0 || !h.Next.Equal(at(t, "2026-12-29 02:00")) {
		t.Fatalf("a new one: %v %+v, next %s", due, missed, h.Next)
	}
	// It was there: due, however long it waited for its turn.
	h1 := *h
	if due, missed := h1.Due(w, at(t, "2026-12-29 03:40"), start); !due || missed.Times != 0 {
		t.Errorf("one that waited its turn: %v %+v", due, missed)
	}
	// It came a minute late.
	h1 = *h
	if due, missed := h1.Due(w, at(t, "2026-12-29 02:01"), at(t, "2026-12-29 02:01")); !due || missed.Times != 0 {
		t.Errorf("a minute late: %v %+v", due, missed)
	}
	// It was not there for three nights.
	h1 = *h
	back := at(t, "2026-12-31 09:00")
	due, missed := h1.Due(w, back, back)
	if due || missed.Times != 3 || missed.How != Missed || !missed.At.Equal(at(t, "2026-12-29 02:00")) || !h1.Next.Equal(at(t, "2027-01-01 02:00")) {
		t.Errorf("three nights: %v %+v, next %s", due, missed, h1.Next)
	}
	// For years.
	hourly := &History{When: When{Every: 1}, Next: at(t, "2020-01-01 00:00")}
	if due, missed := hourly.Due(When{Every: 1}, back, back); due || missed.Times != countedAtMost || !hourly.Next.After(back) {
		t.Errorf("for years: %v %+v, next %s", due, missed.Times, hourly.Next)
	}
	// Another time chosen, and a clock put back.
	h1 = *h
	if due, _ := h1.Due(When{At: 60}, at(t, "2026-12-29 03:00"), start); due || !h1.Next.Equal(at(t, "2026-12-30 01:00")) {
		t.Errorf("at another time: %v, next %s", due, h1.Next)
	}
	h1 = History{When: w, Next: at(t, "2031-01-01 02:00")}
	if due, _ := h1.Due(w, start, start); due || !h1.Next.Equal(at(t, "2026-12-29 02:00")) {
		t.Errorf("a clock put back: %v, next %s", due, h1.Next)
	}
}

func TestATimeThatComesDuringAScanIsSkipped(t *testing.T) {
	w := When{Every: 1}
	h := &History{When: w, Next: at(t, "2026-12-28 02:00")}
	end := at(t, "2026-12-28 04:20")
	skipped := h.Keep(Run{At: at(t, "2026-12-28 02:00"), How: Done}, end)
	if skipped.Times != 2 || skipped.How != Skipped || !skipped.At.Equal(at(t, "2026-12-28 03:00")) || !h.Next.Equal(at(t, "2026-12-28 05:00")) {
		t.Errorf("%+v, next %s", skipped, h.Next)
	}
	if last, ok := h.Last(); !ok || last.How != Done || len(h.Runs) != 2 || h.Runs[0].How != Skipped {
		t.Errorf("%+v", h.Runs)
	}
	// One that somebody asks for takes the place of none, unless it is still under way.
	h = &History{When: w, Next: at(t, "2026-12-28 03:00")}
	if s := h.Keep(Run{At: at(t, "2026-12-28 02:10"), How: Done, Asked: true}, at(t, "2026-12-28 02:20")); s.Times != 0 || !h.Next.Equal(at(t, "2026-12-28 03:00")) {
		t.Errorf("asked for: %+v, next %s", s, h.Next)
	}
	if s := h.Keep(Run{At: at(t, "2026-12-28 02:50"), How: Done, Asked: true}, at(t, "2026-12-28 03:20")); s.Times != 1 || !h.Next.Equal(at(t, "2026-12-28 04:00")) {
		t.Errorf("still under way: %+v, next %s", s, h.Next)
	}
	for range 2 * RunsKept {
		h.Note(Run{How: Done})
	}
	if len(h.Runs) != RunsKept {
		t.Errorf("%d are kept", len(h.Runs))
	}
}
