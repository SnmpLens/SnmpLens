package app

import (
	"slices"
	"testing"
	"time"

	"SnmpLens/internal/remote"
	"SnmpLens/pkg/timewatch"
)

// The supervision watches what the settings say, as soon as they say it, however they were
// changed, and is told again when it is another one.
func TestTheTimeIsWatchedAsTheSettingsSay(t *testing.T) {
	a, _ := newBindApp(t)
	l := &Lifecycle{a: a}
	is := func(when string, want timewatch.Config) {
		t.Helper()
		if s, err := l.TimeWatch(); err != nil || !s.Same(want) {
			t.Errorf("%s: %+v is watched, not %+v (%v)", when, s.Config, want, err)
		}
	}
	change := func(f func(*GeneralSettings)) {
		t.Helper()
		was := l.GeneralSettings()
		g := was
		if f(&g); l.SaveGeneralSettings(was, g) != nil {
			t.Fatal(l.SaveGeneralSettings(was, g))
		}
	}
	is("nothing written", timewatch.Config{})
	change(func(g *GeneralSettings) { g.References.Time = "10.0.0.1, 10.0.0.2" })
	is("servers alone", timewatch.Config{})
	change(func(g *GeneralSettings) { g.TimeWatch.On = true })
	want := timewatch.Config{Servers: []string{"10.0.0.1", "10.0.0.2"}, Every: 5 * time.Minute, Most: 5 * time.Second}
	is("switched on", want)
	change(func(g *GeneralSettings) { g.TimeWatch.Every, g.TimeWatch.Most = 1, 30 })
	want.Every, want.Most = time.Minute, 30*time.Second
	is("more often", want)

	other := t.TempDir()
	eng := testEngine(t, a, other, nil)
	is("another supervision", timewatch.Config{})
	a.followTime(true)
	is("another supervision, told", want)

	// A backup writes the document whole.
	if err := a.StateSave("settings", `{"references":{"time":"10.0.0.3"},"timeWatch":{"on":true,"every":-4,"most":99999}}`); err != nil {
		t.Fatal(err)
	}
	is("restored, with numbers nobody could write", timewatch.Config{Servers: []string{"10.0.0.3"}, Every: 5 * time.Minute, Most: 5 * time.Second})
	change(func(g *GeneralSettings) { g.TimeWatch.On = false })
	is("switched off", timewatch.Config{})

	was := l.GeneralSettings()
	for _, w := range []TimeWatch{{Every: 0, Most: 5}, {Every: 5, Most: 0}, {Every: 1441, Most: 5}} {
		g := was
		g.TimeWatch = w
		if l.SaveGeneralSettings(was, g) == nil {
			t.Errorf("%+v was taken", w)
		}
	}
	a.svc.idle, a.svc.eng = true, eng
	if s, err := l.TimeWatch(); err == nil {
		t.Errorf("beside a service that supervises, this window says it watches %+v", s)
	}
	if _, err := (&Lifecycle{a: &App{}}).TimeWatch(); err == nil {
		t.Error("with nothing supervised, something is watched")
	}
}

// Another account of this computer, whose settings say nothing of the time, opens on the
// service: what it watches stays.
func TestAWindowThatSaysNothingOfTheTimeLeavesTheService(t *testing.T) {
	a, _ := newBindApp(t)
	c := timewatch.Config{Servers: []string{"10.0.0.1"}, Every: time.Minute, Most: time.Second}
	if err := a.host.SetTimeWatch(c); err != nil {
		t.Fatal(err)
	}
	a.svc.client = &remote.Client{}
	a.followTime(true)
	if s, _ := a.host.TimeWatch(); !slices.Equal(s.Servers, c.Servers) {
		t.Errorf("%+v is watched", s.Config)
	}
	if err := a.StateSave("settings", `{"timeWatch":{"on":false}}`); err != nil {
		t.Fatal(err)
	}
	a.followTime(true)
	if s, _ := a.host.TimeWatch(); s.On() {
		t.Errorf("switched off, %+v is watched", s.Config)
	}
}
