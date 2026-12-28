package native

import (
	"context"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// shelf is the supervision as the Dashboard's fake keeps it.
type shelf struct{ *fakeDash }

func (s shelf) MonitorLoadSessions() ([]storage.Session, error) {
	s.dashMu.Lock()
	defer s.dashMu.Unlock()
	return slices.Clone(s.bound), nil
}
func (shelf) MonitorRunning() []string              { return nil }
func (shelf) Standing() ([]monitor.Standing, error) { return nil, nil }
func (shelf) Readings(context.Context, int, []string, func(team.SessionCurves)) error {
	return nil
}

// elsewhere has bob do something to a dashboard, or delete it when change is nil, from
// another window. This one hears of it when it is told.
func (s *shell) elsewhere(id string, told bool, change func(*storage.SessionPreset)) {
	s.t.Helper()
	f := &s.app.fakeDash
	f.dashMu.Lock()
	i := slices.IndexFunc(f.bound, func(x storage.Session) bool { return x.ID == id })
	f.bound = slices.Clone(f.bound)
	if change == nil {
		f.bound = slices.Delete(f.bound, i, i+1)
	} else {
		p := *f.bound[i].Preset
		p.Widgets = slices.Clone(p.Widgets)
		change(&p)
		p.Rev, p.By = p.Rev+1, "bob"
		f.bound[i].Preset, f.bound[i].Name = &p, p.Name
	}
	f.dashMu.Unlock()
	s.u.m.mu.Lock()
	s.u.m.src = shelf{f}
	s.u.m.mu.Unlock()
	if told {
		if err := s.u.m.reload(false); err != nil {
			s.t.Fatal(err)
		}
	}
	s.frame()
}

func titlesOf(ws []preset.Widget) (out []string) {
	for _, w := range ws {
		out = append(out, w.Title)
	}
	return out
}

// Whoever arranges a dashboard that somebody saves meanwhile is told, and by whom: as
// soon as it is known here, or by the refusal when it is not. Theirs is written over
// only by saying so.
func TestADashboardSavedMeanwhileIsNotLost(t *testing.T) {
	for name, told := range map[string]bool{"told": true, "not told": false} {
		t.Run(name, func(t *testing.T) {
			s := openDashboard(t, bench("a", "10.0.0.1"))
			d := s.arrange()
			d.remove(d.step().ids[3])
			s.elsewhere("a", told, func(p *storage.SessionPreset) { p.Widgets[1].Title = "His" })
			if said := strings.Contains(s.drawn(), "bob has saved this dashboard since you opened it."); said != told {
				t.Errorf("it is said: %v", said)
			}
			s.push(&d.save)
			s.settle("asked", func() bool { return s.u.dash.asking != nil && !d.saving })
			s.wants("Save over it?", "bob has saved this dashboard since you opened it. Yours will take its place.")
			if s.app.fakeDash.written("a") != nil {
				t.Error("his is written over before anything is said")
			}
			s.push(&s.u.dash.asking.no)
			if s.u.dash.draft != d {
				t.Fatal("hers is lost by saying no")
			}
			s.push(&d.save)
			s.push(&s.u.dash.asking.yes)
			s.settle("saved", func() bool { return s.u.dash.draft == nil })
			if got := titlesOf(s.app.fakeDash.written("a")); !slices.Equal(got, []string{"Load", "Load over time", "Traffic"}) {
				t.Errorf("written: %v", got)
			}
		})
	}
}

// One that is deleted meanwhile is made again, if that is what is wanted.
func TestADashboardDeletedMeanwhileIsMadeAgain(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"), bench("z", "10.0.0.9"))
	d := s.arrange()
	d.remove(d.step().ids[0])
	first := d.sessions[0].ID
	s.elsewhere(first, true, nil)
	if s.u.dash.draft != d {
		t.Fatal("what was being arranged is gone with it")
	}
	s.wants("This dashboard has been deleted since you opened it.")
	s.push(&d.save)
	s.wants("Make it again?")
	s.push(&s.u.dash.asking.yes)
	s.settle("made", func() bool { return s.u.dash.draft == nil })
	made := s.app.fakeDash.created
	if len(made) != 1 || !slices.Equal(titlesOf(made[0].Widgets), []string{"Load over time", "Traffic", "Ports"}) {
		t.Errorf("made: %+v", made)
	}
}

// A widget's options are set on it wherever somebody else puts it meanwhile, and not
// on another, nor over what they changed of it.
func TestAWidgetIsFollowedWhereItGoes(t *testing.T) {
	swap := func(p *storage.SessionPreset) { p.Widgets[0], p.Widgets[1] = p.Widgets[1], p.Widgets[0] }
	for name, told := range map[string]bool{"told": true, "not told": false} {
		t.Run(name, func(t *testing.T) {
			s := openDashboard(t, bench("a", "10.0.0.1"))
			form := s.openOptions(1)
			form.title.SetText("Mine")
			s.elsewhere("a", told, swap)
			s.push(&form.save)
			s.settle("saved", func() bool { return s.u.dash.form == nil })
			if got := titlesOf(s.app.fakeDash.written("a")); !slices.Equal(got, []string{"Mine", "Load", "Traffic", "Ports"}) {
				t.Errorf("written: %v", got)
			}

			form = s.openOptions(0)
			form.title.SetText("Hers")
			s.elsewhere("a", told, func(p *storage.SessionPreset) { p.Widgets[0].Title = "His" })
			s.push(&form.save)
			s.settle("lost", func() bool { return form.lost && !form.saving })
			s.wants("bob has saved this dashboard since you opened it. This widget is no longer what you opened")
			s.push(&form.save)
			if got := titlesOf(s.app.fakeDash.written("a")); s.u.dash.form != form || form.saving || got[0] != "Mine" {
				t.Errorf("over his: %v", got)
			}
			s.push(&form.cancel)
			if f := s.u.snapshot(); s.u.dash.form != nil || f.board.widgets()[0].Title != "His" {
				t.Errorf("the page has %v", titlesOf(f.board.widgets()))
			}
		})
	}
}

// Of two who take an event at once, the second is told that they were too late, and
// shown who has it.
func TestAnEventSomebodyHasJustTaken(t *testing.T) {
	s, ids := journalOf(t, accounts.Operator, 2)
	p := &s.u.events
	s.app.change(ids[:1], func(e *events.Event) bool { e.TakenBy, e.TakenAt = "bob", "2026-12-26T09:00:00Z"; return true })
	n := len(s.said)
	s.push(&p.row(ids[0]).take)
	s.settle("told", func() bool {
		return slices.Contains(s.said[n:], "Somebody was quicker: the list says who sees to it now")
	})
	s.settle("his", func() bool { return p.items[1].TakenBy == "bob" })
	if got := s.app.takenBy(ids[0]); got != "bob" {
		t.Errorf("taken from him: %q", got)
	}
}
