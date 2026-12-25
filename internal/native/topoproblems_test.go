package native

import (
	"slices"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/pkg/storage"
)

// The devices something is wrong with are listed, those that do not answer
// first and a switch before what hangs from it, and gone through one after the
// other, a folded group being where its devices are.
func TestTheProblemsAreGoneThrough(t *testing.T) {
	s, p := openLarge(t)
	s.size.Y = 2200
	const sw, host, ill, core = "d:10.2.1.10", "d:10.2.20.20", "d:10.3.20.20", "d:10.1.1.1"
	for _, id := range []string{sw, host, ill, core} {
		if p.byID[id] == nil {
			t.Fatalf("no %s among %v", id, p.everyID())
		}
	}
	s.press(key.NameF8, 0)
	s.frame()
	s.wants("Every device asked answers, and no alert is waiting.")
	s.push(&p.boardClose)

	p.answers[sw[2:]], p.answers[host[2:]] = "request timeout", "request timeout"
	alerts := map[string]storage.SourceAlerts{ill: {Total: 2}, core: {Total: 1}}
	s.alerted(p, alerts)
	want := []string{sw, host, core, ill}
	var got []string
	for _, m := range s.u.mapProblems() {
		got = append(got, m.id)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the problems are %v, want %v", got, want)
	}
	s.frame()
	if b := s.u.panelButtons(barFits[0])[panelStudy]; b.Alarm != 4 {
		t.Errorf("the button says %d", b.Alarm)
	}
	// Described one after the other, round and round.
	for i, id := range append(slices.Clone(want), want[0]) {
		s.press(key.NameF8, 0)
		if p.selected != id || p.marks.gone.node != id {
			t.Errorf("step %d: %q chosen, %+v shown, want %s", i, p.selected, p.marks.gone, id)
		}
	}
	s.frame()
	s.wants("Problem 1 of 4", "Does not answer")
	s.press(key.NameF8, key.ModShift)
	if p.selected != ill {
		t.Errorf("before the first: %q", p.selected)
	}
	// One that is well again is followed by what has its place.
	p.choose(chosen{})
	p.problem, p.problemAt = host, 1
	p.answers[host[2:]] = ""
	s.press(key.NameF8, 0)
	if p.selected != core {
		t.Errorf("after one that is well again: %q", p.selected)
	}
	p.answers[host[2:]] = "request timeout"

	// The list, over a map whose groups are folded where all is well.
	s.fromPanel(p, panelStudy, &p.tour)
	s.frame()
	s.wants("Problems", "1 alert to acknowledge · 10.1.1.0/24", "2 alerts to acknowledge · 10.3.20.0/24")
	s.push(&p.foldWell)
	s.frame()
	if len(p.folds) == 0 || len(p.foldWhich(true, true)) != 0 || p.pos[sw] == nil || p.pos[host] == nil {
		t.Fatalf("folded %v", p.folded())
	}
	p.fold(true, p.groupOf[host])
	s.frame()
	s.push(clickOf(p.problemRows, host))
	s.frame()
	if p.selected != "" || p.problem != host || p.marks.gone.net != p.groupOf[host] {
		t.Errorf("from the list: %q chosen, %q gone to, %+v shown", p.selected, p.problem, p.marks.gone)
	}
	// A part seen alone has its own.
	p.isolate(isolation{kind: aloneNet, id: p.groupOf[ill]})
	s.frame()
	if got := s.u.mapProblems(); len(got) == 0 || slices.ContainsFunc(got, func(m mapProblem) bool { return m.id == host }) {
		t.Errorf("alone, the problems are %+v", got)
	}
}

// alerted gives the devices of the map alerts, and has none asked for meanwhile.
func (s *shell) alerted(p *topoPage, alerts map[string]storage.SourceAlerts) {
	s.t.Helper()
	s.settle("the alerts asked for", func() bool { return !p.alertsAsk })
	p.alerts, p.alertsStale, p.alertsNext = alerts, false, time.Now().Add(time.Hour)
}
