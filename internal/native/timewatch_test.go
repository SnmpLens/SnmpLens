package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/ntp"
	"SnmpLens/pkg/timewatch"
)

// watchedTime is what a supervision that asks three servers says after a round.
func watchedTime(now time.Time) timewatch.State {
	good := timewatch.Answer{Offset: 300 * time.Millisecond, Within: time.Millisecond, Stratum: 2}
	return timewatch.State{
		Config: timewatch.Config{Servers: []string{"10.20.0.10", "ntp.example:1123", "10.20.0.12"}, Every: 5 * time.Minute, Most: 5 * time.Second},
		At:     now, Due: now.Add(5 * time.Minute), By: "10.20.0.10", Offset: good.Offset, Within: good.Within,
		Watched: []timewatch.Server{
			{Name: "10.20.0.10", Answer: good, At: now},
			{Name: "ntp.example:1123", Answer: timewatch.Answer{Why: ntp.Silent}, Trouble: timewatch.Trouble{Rounds: 9, Since: now.Add(-time.Hour), Corr: "c1"}},
			{Name: "10.20.0.12", Answer: timewatch.Answer{Why: timewatch.Unset}, Trouble: timewatch.Trouble{Rounds: 1, Since: now}},
		},
	}
}

// Over the clocks of the devices is the one that dates the events, and who it is compared
// with, as the supervision last found them.
func TestTheClockThatIsWatched(t *testing.T) {
	s := openNetwork(t, netClocks)
	now := time.Now()
	show := func(change func(*timewatch.State), texts ...string) string {
		t.Helper()
		w := watchedTime(now)
		change(&w)
		s.u.m.head.time = w
		s.frame()
		s.wants(texts...)
		return s.drawn()
	}
	since := whenShort(now.Add(-time.Hour).Format(time.RFC3339Nano), now)
	got := show(func(*timewatch.State) {}, "This computer’s clock:", "right, 300 ms from 10.20.0.10", "+300 ms",
		"ntp.example:1123", "does not answer since "+since, "not synchronised itself", ", every 5 min", "Watch settings")
	if strings.Contains(got, "not checked") {
		t.Error("a clock that is checked is said not to be")
	}
	show(func(w *timewatch.State) { w.Clock.Rounds, w.Offset = 1, 90*time.Second }, "1m 30s behind 10.20.0.10")
	show(func(w *timewatch.State) { w.Clock.Rounds, w.Offset = 1, -90*time.Second }, "1m 30s ahead of 10.20.0.10")
	show(func(w *timewatch.State) { w.By = "" }, "not checked, no server gives the time")
	show(func(w *timewatch.State) { w.At = time.Time{} }, "about to be checked")
	for why, text := range map[string]string{timewatch.Unknown: "its name has no address", timewatch.Kiss: "refuses to give the time",
		timewatch.Astray: "another time than the others: -2.0 s", ntp.Refused: "does not answer"} {
		show(func(w *timewatch.State) {
			w.Watched[2].Why, w.Watched[2].Offset = why, -2*time.Second
		}, text)
	}

	// Closed since, it says nothing of now.
	got = show(func(w *timewatch.State) { w.At, w.Due = now.Add(-time.Hour), now.Add(-55*time.Minute) }, "not checked since "+since)
	if strings.Contains(got, "+300") || strings.Contains(got, "right,") || strings.Contains(got, "every 5 min") {
		t.Errorf("an hour old, it is shown as how things are: %s", got)
	}

	s.u.anon.on = true
	if got := show(func(*timewatch.State) {}); strings.Contains(got, "10.20.0") || strings.Contains(got, "ntp.example") {
		t.Errorf("not masked: %s", got)
	}
	s.u.anon.on = false

	// Where none is watched it is offered, and leads to where it is set.
	s.u.m.head.time = timewatch.State{}
	s.frame()
	s.wants("Its time is not checked regularly.", "Watch it…")
	s.push(&s.u.network.clocks.watchSet)
	s.frame()
	if !s.u.settings.open {
		t.Fatal("the settings are not opened")
	}
	s.wants("Check the time with them regularly")
	s.frame()
	s.frame()
	if at := s.u.settings.list.Position.Offset; at < 300 {
		t.Errorf("the settings are opened at %d, over what is to be set", at)
	}
}

func TestADifferenceIsSaidAsFarAsItMatters(t *testing.T) {
	for d, want := range map[time.Duration]string{200 * time.Microsecond: "< 1 ms", -200 * time.Microsecond: "< 1 ms", 1700 * time.Microsecond: "+1 ms",
		-900 * time.Millisecond: "-900 ms", 5230 * time.Millisecond: "+5.2 s", -90 * time.Second: "-1m 30s"} {
		if got := aheadText(d); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
	for d, want := range map[time.Duration]string{5 * time.Second: "5 s", 90 * time.Second: "90 s", time.Minute: "1 min", 5 * time.Minute: "5 min", 2 * time.Hour: "2 h"} {
		if got := roundText(d); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
}

func TestTheTimeIsSetToBeWatched(t *testing.T) {
	s := newShell(t, 1200)
	s.app.general.References.Time = "10.20.0.10"
	s.app.general.TimeWatch = app.TimeWatch{Every: 7, Most: 5}
	s.u.openSettings()
	s.frame()
	g := &s.u.settings.general
	if got := s.drawn(); !strings.Contains(got, "Check the time with them regularly") || strings.Contains(got, "Every:") {
		t.Error("the choices are shown before it is asked for, or not offered")
	}
	g.watch.on.Value = true
	s.frame()
	s.wants("Every:", "7 min", "Alert past a difference of:", "5 s", "The clock checked is the one of this computer.")
	if !slices.Equal(g.watch.everies, []int{1, 5, 7, 15, 60}) {
		t.Errorf("one kept that is not usual: %v", g.watch.everies)
	}
	g.watch.every.Choose(4)
	g.watch.most.Choose(3)
	s.frame()
	s.wants("1 h", "1 min")
	g.refTime.SetText(" ")
	s.frame()
	s.wants("Name at least one time server above.")
	g.refTime.SetText("10.20.0.10")
	s.frame()
	s.clickSave()
	s.settle("the settings", func() bool { return s.app.GeneralSettings().TimeWatch == app.TimeWatch{On: true, Every: 60, Most: 60} })

	// On a server it is an administrator's.
	r := newShell(t, 1200)
	r.as(accounts.Reader)
	r.app.general.TimeWatch = app.TimeWatch{On: true, Every: 5, Most: 5}
	r.u.openSettings()
	r.frame()
	r.wants("The clock checked is the server’s, which dates the events.")
}

// An alert about the time names computers, not addresses alone.
func TestAnAlertOfTheTimeIsMasked(t *testing.T) {
	s := newShell(t, 1200)
	e := events.Event{Kind: events.KindSystemTimeLost, TitleKey: "events.timeNone", Summary: "in English",
		Params: map[string]any{"servers": "ntp.example:1123, 10.20.0.10", "computer": "ops-laptop"}}
	if got := s.u.eventTitle(e); got != "No time server gives the time any more (ntp.example:1123, 10.20.0.10): the clock of ops-laptop is not checked" {
		t.Error(got)
	}
	s.u.anon.on = true
	got := s.u.eventTitle(e)
	for _, name := range []string{"ntp.example", "10.20", "laptop"} {
		if strings.Contains(got, name) {
			t.Errorf("not masked: %s", got)
		}
	}
}
