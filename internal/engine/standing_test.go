package engine

import (
	"errors"
	"slices"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// A limit that was given to a device alone stays when its dashboard is arranged, and goes
// when it is given back or when its reading is no longer taken.
func TestALimitOfItsOwnOutlivesTheDashboard(t *testing.T) {
	eng := newTestApp(t)
	was, b := dashboard(t, eng)
	load, twice := was.Series()[0], was.Series()[1]
	sess, err := eng.MonitorSetLimits(was.ID, map[string]*storage.Thresholds{load: {Max: number(50), ForSeconds: 30, AlertEnabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if l := sess.Thresholds[load]; l == nil || *l.Max != 50 || !l.Own || *sess.Thresholds[twice].Max != 90 || sess.Thresholds[twice].Own {
		t.Fatalf("the limits: %+v", sess.Thresholds)
	}
	if sess.Preset.Rev != was.Preset.Rev {
		t.Error("the dashboard counts as arranged")
	}

	b.Name = "arranged"
	if sess, err = saveBoard(eng, was.ID, &b); err != nil || sess.Thresholds[load] == nil || *sess.Thresholds[load].Max != 50 || !sess.Thresholds[load].Own {
		t.Errorf("arranged: %+v, %v", sess.Thresholds, err)
	}
	for _, wrong := range []map[string]*storage.Thresholds{
		{load: {Min: number(3), Max: number(2)}}, {"1.3.6.1.9": {Max: number(2)}}, {load: nil, "1.3.6.1.9": nil},
	} {
		if _, err := eng.MonitorSetLimits(was.ID, wrong); err == nil {
			t.Errorf("%v is taken", wrong)
		}
	}
	if sess, err = eng.MonitorSetLimits(was.ID, map[string]*storage.Thresholds{load: nil}); err != nil || *sess.Thresholds[load].Max != 90 || sess.Thresholds[load].Own {
		t.Errorf("given back: %+v, %v", sess.Thresholds[load], err)
	}

	// None at all is a limit of its own too.
	if sess, err = eng.MonitorSetLimits(was.ID, map[string]*storage.Thresholds{twice: {}}); err != nil || sess.Thresholds[twice].Max != nil || !sess.Thresholds[twice].Own {
		t.Errorf("without one: %+v, %v", sess.Thresholds[twice], err)
	}
	b.Widgets, b.Calcs = []preset.Widget{{Kind: preset.KindValue, OIDs: []string{load}, Threshold: &preset.Threshold{Max: number(90)}}}, nil
	if sess, err = saveBoard(eng, was.ID, &b); err != nil || len(sess.Thresholds) != 1 {
		t.Errorf("the limit of what is no longer read: %+v, %v", sess.Thresholds, err)
	}
}

// What a state is called depends on the window a dashboard was arranged in, and which states
// are wrong does not.
func TestALimitIsTheSameInOtherWords(t *testing.T) {
	limit := func(states map[string]string, max *float64) *storage.Thresholds {
		return &storage.Thresholds{Is: states, Max: max, AlertEnabled: true}
	}
	down := limit(map[string]string{"2": "down"}, nil)
	for _, c := range []struct {
		a, b *storage.Thresholds
		same bool
	}{
		{down, limit(map[string]string{"2": "en panne"}, nil), true},
		{down, limit(map[string]string{"2": "down", "7": "lower layer down"}, nil), false},
		{down, limit(map[string]string{"3": "down"}, nil), false},
		{down, limit(nil, nil), false},
		{limit(nil, number(90)), limit(nil, number(90)), true},
		{limit(nil, number(90)), limit(nil, number(80)), false},
		{down, nil, false}, {nil, nil, true},
	} {
		if sameBand(c.a, c.b) != c.same || sameBand(c.b, c.a) != c.same {
			t.Errorf("%+v and %+v: same %v", c.a, c.b, !c.same)
		}
	}
}

func TestASessionMadeByHandForgetsAReading(t *testing.T) {
	eng := newTestApp(t)
	const a, b = "1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.25.1.1.0"
	id, err := eng.MonitorCreate(SessionDraft{Name: "by hand", OIDs: []string{a, b}, Targets: []string{"127.0.0.1"}, IntervalMs: 60000, SnmpVersion: "v2c",
		Thresholds: map[string]*storage.Thresholds{a: {Max: number(1), AlertEnabled: true}, b: {Max: number(1), AlertEnabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := eng.MonitorForget(id, []string{a})
	if err != nil || s.OID != b || len(s.Thresholds) != 1 || s.Thresholds[b] == nil {
		t.Errorf("left: %+v, %v", s, err)
	}
	if _, err := eng.MonitorForget(id, []string{b}); err == nil {
		t.Error("a session that reads nothing is kept")
	}
	drawn, _ := dashboard(t, eng)
	if _, err := eng.MonitorForget(drawn.ID, []string{drawn.Series()[0]}); err == nil {
		t.Error("a reading is taken out of a dashboard behind it")
	}
	// What was asked for by hand under names of its own loses a reading, then a widget.
	const up, load = "1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.25.3.3.1.2."
	d, err := Board{Name: "by hand", IntervalMs: 60000, Widgets: []preset.Widget{{Kind: preset.KindValue, Title: "Up", OIDs: []string{up}},
		{Kind: preset.KindRanking, Title: "Load", OIDs: []string{load + "1", load + "2"}, OIDLabels: map[string]string{load + "1": "one", load + "2": "two"}, Threshold: &preset.Threshold{Max: number(90)}}}}.Draft()
	if err != nil {
		t.Fatal(err)
	}
	d.Targets, d.SnmpVersion, d.Preset.Hand = []string{"127.0.0.1"}, "v2c", true
	if id, err = eng.MonitorCreate(d); err != nil {
		t.Fatal(err)
	}
	if s, err = eng.MonitorForget(id, []string{load + "2"}); err != nil || len(s.Preset.Widgets) != 2 || !slices.Equal(s.Preset.Widgets[1].OIDs, []string{load + "1"}) || len(s.Preset.Widgets[1].OIDLabels) != 1 || len(s.Thresholds) != 1 {
		t.Errorf("one row less: %+v, %v", s, err)
	}
	if s, err = eng.MonitorForget(id, []string{up}); err != nil || len(s.Preset.Widgets) != 1 || s.OID != load+"1" || s.Preset.Rev != 2 || !s.Preset.Hand {
		t.Errorf("one thing less: %+v, %v", s, err)
	}
	if _, err := eng.MonitorForget("nobody", []string{b}); !errors.Is(err, ErrGone) {
		t.Errorf("of a session that is not there: %v", err)
	}
}

// What stands is what was raised and has not ended, and never what is only past its limit.
func TestWhatStandsIsWhatWasRaised(t *testing.T) {
	eng := newTestApp(t)
	eng.initEvaluator()
	s, _ := dashboard(t, eng)
	load := s.Series()[0]
	at := time.Now().UTC().Truncate(time.Second)
	round := func(after time.Duration, target string, v *float64) {
		t.Helper()
		sample := monitor.Sample{Target: target, OID: load, Timestamp: at.Add(after).Format(time.RFC3339), Value: v}
		if v == nil {
			sample.Error = "timeout"
		}
		if err := eng.evaluator.Ingest(s.ID, s.Name, []monitor.Sample{sample}, map[string]*monitor.Threshold{load: {Max: number(90), ForSeconds: 60, AlertEnabled: true}}); err != nil {
			t.Fatal(err)
		}
	}
	standing := func() []monitor.Standing {
		t.Helper()
		list, err := eng.MonitorStanding()
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	round(0, "10.0.0.1", number(95))
	if list := standing(); len(list) != 0 {
		t.Errorf("not for long enough yet: %+v", list)
	}
	round(time.Minute, "10.0.0.1", number(96))
	round(2*time.Minute, "10.0.0.2", nil)
	round(3*time.Minute, "10.0.0.2", nil)
	want := []monitor.Standing{
		{SessionID: s.ID, Target: "10.0.0.1", OID: load, Kind: "above", Since: at.Format(time.RFC3339)},
		{SessionID: s.ID, Target: "10.0.0.2", Kind: monitor.KindSilent, Since: at.Add(2 * time.Minute).Format(time.RFC3339)},
	}
	if list := standing(); !slices.Equal(list, want) {
		t.Errorf("standing:\n%+v\nwant\n%+v", list, want)
	}
	round(4*time.Minute, "10.0.0.1", number(10))
	round(4*time.Minute, "10.0.0.2", number(10))
	if list := standing(); len(list) != 0 {
		t.Errorf("once they ended: %+v", list)
	}
	if evs, err := eng.EventsQuery(events.Filter{Limit: 10}); err != nil || len(evs.Items) != 4 {
		t.Errorf("%d events, %v", len(evs.Items), err)
	}
}
