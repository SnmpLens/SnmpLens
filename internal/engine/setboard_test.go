package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

func number(v float64) *float64 { return &v }

// dashboard is a session drawn as one board: a load and twice it.
func dashboard(t *testing.T, eng *Engine) (storage.Session, Board) {
	t.Helper()
	load := "1.3.6.1.2.1.25.3.3.1.2.1"
	p, calcs := preset.Materialise(preset.Preset{Widgets: []preset.Widget{{Kind: preset.KindChart, Title: "Load", OIDs: []string{load},
		Calcs: []preset.Calc{{Name: "twice", Formula: load + " * 2"}}, Threshold: &preset.Threshold{Max: number(90)}}}})
	b := Board{Name: "server", IntervalMs: 60000, Widgets: p.Widgets, Calcs: calcs}
	d, err := b.Draft()
	if err != nil {
		t.Fatal(err)
	}
	d.Targets, d.SnmpVersion, d.Preset.File = []string{"127.0.0.1"}, "v2c", "x.json"
	id, err := eng.MonitorCreate(d)
	if err != nil {
		t.Fatal(err)
	}
	s, err := eng.findSession(id)
	if err != nil {
		t.Fatal(err)
	}
	return s, b
}

// saveBoard writes a dashboard as a window that saves it again and again does, each
// time from the one it wrote before.
func saveBoard(eng *Engine, id string, b *Board) (storage.Session, error) {
	s, err := eng.MonitorSetBoard(id, *b)
	if err == nil {
		b.Rev = s.Preset.Rev
	}
	return s, err
}

// Two windows save one dashboard: the second is told, and what the first wrote stays
// until somebody who has seen it writes over it.
func TestADashboardSavedMeanwhileIsNotLost(t *testing.T) {
	eng := newTestApp(t)
	was, b := dashboard(t, eng)
	theirs, mine := b, b
	theirs.Name, theirs.By, mine.Name, mine.By = "Theirs", "bob", "Mine", "alice"
	sess, err := eng.MonitorSetBoard(was.ID, theirs)
	if err != nil || sess.Preset.Rev != 1 || sess.Preset.By != "bob" {
		t.Fatalf("saved first: %+v, %v", sess.Preset, err)
	}
	if _, err := eng.MonitorSetBoard(was.ID, mine); !errors.Is(err, ErrOvertaken) {
		t.Errorf("saved over what was never seen: %v", err)
	}
	if sess, _ = eng.findSession(was.ID); sess.Name != "Theirs" {
		t.Errorf("theirs is lost: %+v", sess)
	}
	mine.Rev = sess.Preset.Rev
	if sess, err = eng.MonitorSetBoard(was.ID, mine); err != nil || sess.Name != "Mine" || sess.Preset.Rev != 2 || sess.Preset.By != "alice" {
		t.Errorf("saved once theirs was seen: %+v, %v", sess, err)
	}

	// Many at once, from the same one: one of them is written.
	done := make(chan error)
	for i := range 8 {
		b := mine
		b.Name, b.Rev = fmt.Sprint("at once ", i), sess.Preset.Rev
		go func() {
			_, err := eng.MonitorSetBoard(was.ID, b)
			done <- err
		}()
	}
	written := 0
	for range 8 {
		if err := <-done; err == nil {
			written++
		} else if !errors.Is(err, ErrOvertaken) {
			t.Error(err)
		}
	}
	if written != 1 {
		t.Errorf("%d of 8 saved at once were written", written)
	}
	if err := eng.MonitorDeleteSession(was.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.MonitorSetBoard(was.ID, mine); !errors.Is(err, ErrGone) {
		t.Errorf("saved once deleted: %v", err)
	}
}

// How a widget is drawn is written into the session: its history, its readings
// and its credentials stay, and only the drawing and the bands move.
func TestAWidgetIsSetWithoutARebind(t *testing.T) {
	eng := newTestApp(t)
	was, b := dashboard(t, eng)
	load, key := was.Series()[0], was.Series()[1]

	b.Widgets = []preset.Widget{{Kind: preset.KindChart, Title: "Processor", OIDs: []string{load, key},
		Threshold: &preset.Threshold{Max: number(95), WarnMax: number(70), ForSeconds: 60}, View: &preset.View{Style: preset.StyleBars, PeriodSec: 86400}}}
	sess, err := saveBoard(eng, was.ID, &b)
	if err != nil {
		t.Fatal(err)
	}
	if sess.ID != was.ID || sess.OID != load || !slices.Equal(sess.Calcs, was.Calcs) || sess.Preset.File != "x.json" {
		t.Errorf("what is polled moved: %+v", sess)
	}
	w := sess.Preset.Widgets[0]
	if w.Title != "Processor" || w.View == nil || w.View.Style != preset.StyleBars || *w.Threshold.WarnMax != 70 {
		t.Errorf("kept %+v", w)
	}
	if b := sess.Thresholds[load]; b == nil || *b.Max != 95 || b.ForSeconds != 60 || !b.AlertEnabled {
		t.Errorf("the band the session judges by: %+v", b)
	}

	// A band taken off is taken off the session as well: the device has none, by somebody's
	// word, and its model does not bring it back.
	b.Widgets[0].Threshold = nil
	if sess, err = saveBoard(eng, was.ID, &b); err != nil {
		t.Fatal(err)
	}
	for _, reading := range []string{load, key} {
		if limit := sess.Thresholds[reading]; limit == nil || !limit.Own || limit.Max != nil || limit.AlertEnabled {
			t.Errorf("a band taken off stays on %s: %+v", reading, limit)
		}
	}

	for name, c := range map[string]struct {
		widgets []preset.Widget
		says    string
	}{
		"a value nobody computes": {[]preset.Widget{{Kind: preset.KindValue, OIDs: []string{"calc:9999999999"}}}, "1 problem"},
		"an option nobody knows":  {[]preset.Widget{{Kind: preset.KindValue, OIDs: []string{load}, View: &preset.View{Size: "huge"}}}, "1 problem"},
		"more than it can draw":   {[]preset.Widget{{Kind: preset.KindValue, OIDs: slices.Repeat([]string{load}, 20)}}, "1 problem"},
		"no device's reading":     {[]preset.Widget{{Kind: preset.KindValue, OIDs: []string{"1.3.6.1.2.1.2.2.1.8.{#}"}}}, "1 problem"},
		"nothing":                 {nil, "1 problem"},
	} {
		b.Widgets = c.widgets
		if _, err := saveBoard(eng, was.ID, &b); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if sess, _ := eng.findSession(was.ID); sess.Preset.Widgets[0].Title != "Processor" {
		t.Error("a change that was refused was written")
	}

	b.Widgets = []preset.Widget{{Kind: preset.KindText, Title: "Notes", Text: "Nothing to read"}}
	if _, err := saveBoard(eng, was.ID, &b); err == nil {
		t.Error("a session was left with nothing to poll")
	}

	plain, err := eng.storage.CreateSession("no dashboard", load, []string{"127.0.0.1"}, 60000, "v2c", "2026-12-24T10:00:00Z", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.Widgets = alone(load)
	if _, err := eng.MonitorSetBoard(plain, b); err == nil {
		t.Error("a session bound from no preset was given widgets")
	}
}

func alone(oid string) []preset.Widget {
	return []preset.Widget{{Kind: preset.KindValue, Title: "Value", OIDs: []string{oid}}}
}

// What a dashboard polls follows its widgets, and the session stays the one it
// was, its history with it.
func TestADashboardPollsWhatItsWidgetsShow(t *testing.T) {
	eng := newTestApp(t)
	was, b := dashboard(t, eng)
	load, uptime := was.Series()[0], "1.3.6.1.2.1.1.3.0"
	v := 42.0
	eng.storage.QueueDataPoints([]storage.DataPoint{{SessionID: was.ID, Target: "127.0.0.1", Timestamp: "2026-12-24T10:00:00Z", OID: load, Value: &v}})

	b.Name, b.IntervalMs = "Uptime alone", 30000
	b.Widgets, b.Calcs = alone(uptime), append(b.Calcs, calc.Value{Key: "calc:0000000000", Formula: uptime + " / 100"})
	sess, err := saveBoard(eng, was.ID, &b)
	if err != nil {
		t.Fatal(err)
	}
	if sess.ID != was.ID || sess.OID != uptime || len(sess.Calcs) != 0 || sess.IntervalMs != 30000 || sess.Name != "Uptime alone" || sess.Preset.Name != "Uptime alone" {
		t.Errorf("polls %+v", sess)
	}
	if len(sess.Thresholds) != 0 {
		t.Errorf("still judges %+v", sess.Thresholds)
	}
	// Written by the batch, a moment later.
	var got []storage.DataPoint
	for until := time.Now().Add(30 * time.Second); len(got) == 0 && time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if got, err = eng.storage.QueryDataPoints(was.ID, "", "", 0); err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 1 || *got[0].Value != 42 {
		t.Errorf("its history: %+v", got)
	}
}

// A table's cells are its rows and columns, whatever the list beside them says:
// changing either is changing what is polled.
func TestATableIsSetByItsRowsAndColumns(t *testing.T) {
	eng := newTestApp(t)
	b := Board{Name: "switch", IntervalMs: 60000, Widgets: []preset.Widget{{Kind: preset.KindTable, Title: "Ports", Rows: []preset.Instance{{Suffix: "1", Label: "eth0"}, {Suffix: "2"}},
		Columns: []preset.Column{{Name: "State", OID: "1.3.6.1.2.1.2.2.1.8.{#}"}, {Name: "Load", Formula: "rate(1.3.6.1.2.1.2.2.1.10.{#}) * 8"}}}}}
	d, err := b.Draft()
	if err != nil {
		t.Fatal(err)
	}
	d.Targets, d.SnmpVersion = []string{"127.0.0.1"}, "v2c"
	id, err := eng.MonitorCreate(d)
	if err != nil {
		t.Fatal(err)
	}
	set := func(change func(w *preset.Widget)) (storage.Session, error) {
		t.Helper()
		w := d.Preset.Widgets[0]
		w.Columns = slices.Clone(w.Columns)
		change(&w)
		b.Widgets = []preset.Widget{w}
		return saveBoard(eng, id, &b)
	}
	load := d.Preset.Widgets[0].Columns[1]
	sess, err := set(func(w *preset.Widget) {
		w.Columns[1].Name, w.Columns[1].Threshold = "Traffic", &preset.Threshold{Max: number(1e9)}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"1", "2"} {
		if b := sess.Thresholds[load.Reading(line)]; b == nil || *b.Max != 1e9 {
			t.Errorf("line %s is judged by %+v", line, b)
		}
	}
	if len(sess.Calcs) != 2 || sess.Calcs[0].Name != "eth0 Traffic" {
		t.Errorf("computes %+v", sess.Calcs)
	}
	if sess, err = set(func(w *preset.Widget) { w.Rows = append(slices.Clone(w.Rows), preset.Instance{Suffix: "3"}) }); err != nil {
		t.Fatal(err)
	}
	if len(sess.Calcs) != 3 || len(sess.OIDs()) != 3 || len(sess.Preset.Widgets[0].OIDs) != 6 {
		t.Errorf("a line more: polls %v, computes %+v", sess.OIDs(), sess.Calcs)
	}
	if sess, err = set(func(w *preset.Widget) { w.Columns = w.Columns[:1] }); err != nil || len(sess.Calcs) != 0 || len(sess.OIDs()) != 2 {
		t.Errorf("a column less: %+v, %v", sess, err)
	}
}

// An incident about a reading that is no longer polled ends, saying so: nothing
// would ever find it back in range. As it does when the session goes.
func TestAnIncidentEndsWithItsReading(t *testing.T) {
	eng := newTestApp(t)
	eng.initEvaluator()
	was, b := dashboard(t, eng)
	load := was.Series()[0]
	over := func(sess storage.Session) {
		t.Helper()
		v := 95.0
		if err := eng.evaluator.Ingest(sess.ID, sess.Name, []monitor.Sample{{Target: "127.0.0.1", OID: load, Timestamp: "2026-12-24T10:00:00Z", Value: &v}}, toMonitorThresholds(sess.Thresholds)); err != nil {
			t.Fatal(err)
		}
	}
	last := func() events.Event {
		t.Helper()
		page, err := eng.EventsQuery(events.Filter{Categories: []string{events.CategoryThreshold}, Limit: 1})
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("the journal: %+v, %v", page, err)
		}
		return page.Items[0]
	}
	over(was)
	opened := last()
	if opened.Kind != events.KindThresholdOpened {
		t.Fatalf("no incident: %+v", opened)
	}
	widgets := b.Widgets
	b.Widgets = alone("1.3.6.1.2.1.1.3.0")
	if _, err := saveBoard(eng, was.ID, &b); err != nil {
		t.Fatal(err)
	}
	if e := last(); e.Kind != events.KindThresholdUnwatched || e.State != events.StateResolved || e.CorrID != opened.CorrID {
		t.Errorf("ended by %+v", e)
	}

	b.Widgets = widgets
	sess, err := saveBoard(eng, was.ID, &b)
	if err != nil {
		t.Fatal(err)
	}
	over(sess)
	if e := last(); e.Kind != events.KindThresholdOpened {
		t.Fatalf("no second incident: %+v", e)
	}
	if err := eng.MonitorDeleteSession(was.ID); err != nil {
		t.Fatal(err)
	}
	if e := last(); e.Kind != events.KindThresholdUnwatched {
		t.Errorf("the session deleted: %+v", e)
	}
}

// What a device's session is a part of is written with it, and taken away with
// it.
func TestASessionIsAPartOfADashboard(t *testing.T) {
	eng := newTestApp(t)
	was, b := dashboard(t, eng)
	b.Shared = "paris"
	for i := range b.Widgets {
		b.Widgets[i].Part = i + 3
	}
	sess, err := saveBoard(eng, was.ID, &b)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Preset.Board != "paris" || sess.Preset.Widgets[0].Part != 3 || sess.Preset.File != was.Preset.File {
		t.Errorf("written: %+v", sess.Preset)
	}
	b.Shared = ""
	if sess, err = saveBoard(eng, was.ID, &b); err != nil || sess.Preset.Board != "" {
		t.Errorf("taken away: %+v, %v", sess.Preset, err)
	}
}
