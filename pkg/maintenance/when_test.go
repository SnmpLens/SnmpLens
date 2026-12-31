package maintenance

import (
	"errors"
	"testing"
	"time"
	_ "time/tzdata"
)

func paris(t *testing.T, s string) time.Time {
	t.Helper()
	z, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", s, z)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func window(t *testing.T, from, to, again string) Window {
	w := Window{Reason: "work", Devices: []Device{{Address: "10.0.0.1"}}, Start: paris(t, from), End: paris(t, to), Again: again, Zone: "Europe/Paris"}
	return w
}

func said(t *testing.T, s Span) string {
	t.Helper()
	z := paris(t, "2026-01-01 00:00").Location()
	return s.From.In(z).Format("2006-01-02 15:04") + " " + s.To.In(z).Format("2006-01-02 15:04")
}

func TestWhenAWindowComesNext(t *testing.T) {
	weekend := window(t, "2027-01-02 23:00", "2027-01-03 02:00", Weekly)
	weekend.Days = []int{6}
	last := window(t, "2026-11-30 12:00", "2026-11-30 12:30", Monthly)
	last.Last = true
	twice := window(t, "2026-12-29 06:00", "2026-12-29 07:00", Weekly) // a Tuesday, on Mondays and Thursdays
	twice.Days = []int{1, 4}
	for _, c := range []struct {
		name  string
		w     Window
		after string
		want  []string
	}{
		{"once", window(t, "2026-12-31 20:00", "2027-01-02 06:00", Once), "2026-12-31 19:00", []string{"2026-12-31 20:00 2027-01-02 06:00"}},
		{"every day, over midnight", window(t, "2026-12-30 23:00", "2026-12-31 02:00", Daily), "2026-12-30 23:00",
			[]string{"2026-12-31 23:00 2027-01-01 02:00", "2027-01-01 23:00 2027-01-02 02:00"}},
		{"Saturdays", weekend, "2027-01-01 10:00", []string{"2027-01-02 23:00 2027-01-03 02:00", "2027-01-09 23:00 2027-01-10 02:00"}},
		{"from the first of its days", twice, "2026-12-01 00:00", []string{"2026-12-31 06:00 2026-12-31 07:00", "2027-01-04 06:00 2027-01-04 07:00"}},
		{"the 31st, in the months that have one", window(t, "2026-12-31 12:00", "2026-12-31 13:00", Monthly), "2026-12-01 00:00",
			[]string{"2026-12-31 12:00 2026-12-31 13:00", "2027-01-31 12:00 2027-01-31 13:00", "2027-03-31 12:00 2027-03-31 13:00", "2027-05-31 12:00 2027-05-31 13:00"}},
		{"the last day of the month", last, "2027-01-15 00:00", []string{"2027-01-31 12:00 2027-01-31 12:30", "2027-02-28 12:00 2027-02-28 12:30"}},
		{"the hours of the clock over a change of hour", window(t, "2027-03-26 23:00", "2027-03-27 02:00", Daily), "2027-03-26 12:00",
			[]string{"2027-03-26 23:00 2027-03-27 02:00", "2027-03-27 23:00 2027-03-28 03:00", "2027-03-28 23:00 2027-03-29 02:00"}},
	} {
		if _, err := c.w.Check(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		at := paris(t, c.after)
		for _, want := range c.want {
			s, ok := c.w.Next(at)
			if !ok || said(t, s) != want {
				t.Errorf("%s: after %v: %s %v, want %s", c.name, at, said(t, s), ok, want)
				break
			}
			at = s.From
		}
	}
	if s, ok := window(t, "2026-12-31 20:00", "2026-12-31 21:00", Once).Next(paris(t, "2026-12-31 20:00")); ok {
		t.Errorf("one that has begun comes again: %v", s)
	}
}

// The night the clocks go back has 23:00 to 02:00 an hour longer than they say, or not,
// whether 02:00 is the first or the second: it is still those hours on the clock.
func TestTheHoursAreThoseOfTheClock(t *testing.T) {
	w := window(t, "2026-10-20 23:00", "2026-10-21 04:00", Daily)
	for night, want := range map[string]time.Duration{"2026-10-23 12:00": 5 * time.Hour, "2026-10-24 12:00": 6 * time.Hour, "2027-03-27 12:00": 4 * time.Hour} {
		s, _ := w.Next(paris(t, night))
		if got := s.To.Sub(s.From); got != want || s.From.In(w.zone()).Hour() != 23 || s.To.In(w.zone()).Hour() != 4 {
			t.Errorf("%s: %s, %v long, want %v", night, said(t, s), got, want)
		}
	}
	// Both ends in the hour that night has not: it is there all the same.
	gone := window(t, "2027-03-20 02:15", "2027-03-20 02:45", Daily)
	if s, ok := gone.Next(paris(t, "2027-03-27 12:00")); !ok || s.To.Sub(s.From) != 30*time.Minute {
		t.Errorf("in the hour that is not: %v %v", s, ok)
	}
}

func TestAMomentIsInAWindow(t *testing.T) {
	w := window(t, "2027-01-02 23:00", "2027-01-03 02:00", Weekly)
	w.Days = []int{6}
	for at, want := range map[string]bool{
		"2027-01-02 22:59": false, "2027-01-02 23:00": true, "2027-01-03 01:59": true, "2027-01-03 02:00": false,
		"2027-01-09 23:30": true, "2027-01-08 23:30": false, "2026-12-26 23:30": false,
	} {
		if _, ok := w.At(paris(t, at)); ok != want {
			t.Errorf("%s: %v, want %v", at, ok, want)
		}
	}
}

func TestTheTimesThatWereMissedAreKnown(t *testing.T) {
	w := window(t, "2026-12-01 23:00", "2026-12-02 02:00", Daily)
	all := w.Begun(paris(t, "2026-12-05 12:00"), paris(t, "2026-12-08 23:00"), 100)
	if len(all) != 4 || said(t, all[0]) != "2026-12-05 23:00 2026-12-06 02:00" || said(t, all[3]) != "2026-12-08 23:00 2026-12-09 02:00" {
		t.Errorf("%v", all)
	}
	if some := w.Begun(paris(t, "2026-12-05 12:00"), paris(t, "2026-12-08 23:00"), 2); len(some) != 2 || !some[1].From.Equal(all[3].From) {
		t.Errorf("the last ones: %v", some)
	}
}

func TestWhatTwoHaveInCommonIsCountedOnce(t *testing.T) {
	at := func(from, to string) Span { return Span{paris(t, "2027-01-02 "+from), paris(t, "2027-01-02 "+to)} }
	if got := Union([]Span{at("10:00", "12:00"), at("01:00", "03:00"), at("02:00", "04:00"), at("10:30", "11:00")}); got != 5*time.Hour {
		t.Errorf("%v", got)
	}
}

func TestAWindowIsRefused(t *testing.T) {
	good := func() Window { return window(t, "2027-01-02 10:00", "2027-01-02 11:00", Once) }
	for name, c := range map[string]struct {
		change func(*Window)
		want   error
	}{
		"nothing":     {func(*Window) {}, nil},
		"reason":      {func(w *Window) { w.Reason = "  \n" }, ErrNoReason},
		"device":      {func(w *Window) { w.Devices = []Device{{}} }, ErrNoDevice},
		"end":         {func(w *Window) { w.End = w.Start }, ErrEnds},
		"long":        {func(w *Window) { w.End = w.Start.Add(32 * 24 * time.Hour) }, ErrTooLong},
		"a day again": {func(w *Window) { w.Again, w.End = Daily, w.Start.Add(24*time.Hour) }, ErrADay},
		"no day":      {func(w *Window) { w.Again = Weekly }, ErrNoDay},
		"a wrong day": {func(w *Window) { w.Again, w.Days = Weekly, []int{8} }, ErrNoDay},
		"zone":        {func(w *Window) { w.Zone = "Europe/Nowhere" }, ErrZone},
		"again":       {func(w *Window) { w.Again = "yearly" }, ErrAgain},
	} {
		w := good()
		c.change(&w)
		if _, err := w.Check(); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	w := good()
	w.Reason, w.Days, w.Last = " new \t firmware\n", []int{3}, true
	w.Devices = []Device{{Address: "b"}, {Address: "a", Name: "one"}, {Address: "a"}}
	if w, err := w.Check(); err != nil || w.Reason != "new firmware" || len(w.Devices) != 2 || w.Devices[0].Name != "one" || w.Days != nil || w.Last {
		t.Errorf("%+v %v", w, err)
	}
}
