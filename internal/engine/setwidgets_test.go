package engine

import (
	"strings"
	"testing"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// A widget is set in the session it is drawn from: its history, its readings
// and its credentials stay, and only the drawing and the bands move.
func TestAWidgetIsSetWithoutARebind(t *testing.T) {
	eng := newTestApp(t)
	f := func(v float64) *float64 { return &v }
	load, key := "1.3.6.1.2.1.25.3.3.1.2.1", "calc:0123456789"
	was := []preset.Widget{{Kind: preset.KindChart, Title: "Load", OIDs: []string{load, key}, Threshold: &preset.Threshold{Max: f(90)}}}
	id, err := eng.MonitorCreate(SessionDraft{Name: "server", OIDs: []string{load}, Targets: []string{"127.0.0.1"}, IntervalMs: 60000, SnmpVersion: "v2c",
		Calcs: []calc.Value{{Key: key, Name: "twice", Formula: load + " * 2"}}, Thresholds: BandsOf(was),
		Preset: &storage.SessionPreset{File: "x.json", Name: "X", FormatVersion: 1, Widgets: was}})
	if err != nil {
		t.Fatal(err)
	}

	set := []preset.Widget{{Kind: preset.KindChart, Title: "Processor", OIDs: []string{load, key},
		Threshold: &preset.Threshold{Max: f(95), WarnMax: f(70), ForSeconds: 60}, View: &preset.View{Style: preset.StyleBars, PeriodSec: 86400}}}
	sess, err := eng.MonitorSetWidgets(id, set)
	if err != nil {
		t.Fatal(err)
	}
	if sess.ID != id || sess.OID != load || len(sess.Calcs) != 1 || sess.Preset.File != "x.json" {
		t.Errorf("what is polled moved: %+v", sess)
	}
	w := sess.Preset.Widgets[0]
	if w.Title != "Processor" || w.View == nil || w.View.Style != preset.StyleBars || *w.Threshold.WarnMax != 70 {
		t.Errorf("kept %+v", w)
	}
	if b := sess.Thresholds[load]; b == nil || *b.Max != 95 || b.ForSeconds != 60 || !b.AlertEnabled {
		t.Errorf("the band the session judges by: %+v", b)
	}

	// A band taken off is taken off the session as well.
	set[0].Threshold = nil
	if sess, err = eng.MonitorSetWidgets(id, set); err != nil || len(sess.Thresholds) != 0 {
		t.Errorf("a band taken off stays: %+v, %v", sess.Thresholds, err)
	}

	for name, c := range map[string]struct {
		widgets []preset.Widget
		says    string
	}{
		"a reading it does not have":  {[]preset.Widget{{Kind: preset.KindValue, OIDs: []string{"1.3.6.1.2.1.1.3.0"}}}, "does not read"},
		"a value it does not compute": {[]preset.Widget{{Kind: preset.KindValue, OIDs: []string{"calc:9999999999"}}}, "does not read"},
		"a formula":                   {[]preset.Widget{{Kind: preset.KindValue, Calcs: []preset.Calc{{Formula: load + " * 3"}}}}, "does not compute"},
		"an option nobody knows":      {[]preset.Widget{{Kind: preset.KindValue, OIDs: []string{load}, View: &preset.View{Size: "huge"}}}, "1 problem"},
		"nothing":                     {nil, "1 problem"},
	} {
		if _, err := eng.MonitorSetWidgets(id, c.widgets); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if sess, _ := eng.findSession(id); sess.Preset.Widgets[0].Title != "Processor" {
		t.Error("a change that was refused was written")
	}

	plain, err := eng.storage.CreateSession("no dashboard", load, []string{"127.0.0.1"}, 60000, "v2c", "2026-12-24T10:00:00Z", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.MonitorSetWidgets(plain, set); err == nil {
		t.Error("a session bound from no preset was given widgets")
	}
}

// A table bound is its columns over the device's lines: its columns are set,
// and its lines are the device's.
func TestATableIsSetWithoutARebind(t *testing.T) {
	eng := newTestApp(t)
	f := func(v float64) *float64 { return &v }
	p := preset.Preset{Widgets: []preset.Widget{{Kind: preset.KindTable, Title: "Ports", Rows: []preset.Instance{{Suffix: "1", Label: "eth0"}, {Suffix: "2"}},
		Columns: []preset.Column{{Name: "State", OID: "1.3.6.1.2.1.2.2.1.8.{#}"}, {Name: "Load", Formula: "rate(1.3.6.1.2.1.2.2.1.10.{#}) * 8"}}}}}
	bound, calcs := preset.Materialise(p)
	id, err := eng.MonitorCreate(SessionDraft{Name: "switch", OIDs: preset.PollOIDs(bound), Calcs: calcs, Targets: []string{"127.0.0.1"}, IntervalMs: 60000, SnmpVersion: "v2c",
		Preset: &storage.SessionPreset{File: "x.json", Name: "X", FormatVersion: 2, Widgets: bound.Widgets}})
	if err != nil {
		t.Fatal(err)
	}
	set := func(change func(w *preset.Widget)) (storage.Session, error) {
		w := bound.Widgets[0]
		w.Columns = append([]preset.Column(nil), w.Columns...)
		change(&w)
		return eng.MonitorSetWidgets(id, []preset.Widget{w})
	}
	sess, err := set(func(w *preset.Widget) {
		w.Columns[1].Name, w.Columns[1].Threshold = "Traffic", &preset.Threshold{Max: f(1e9)}
	})
	if err != nil {
		t.Fatal(err)
	}
	load := bound.Widgets[0].Columns[1]
	for _, line := range []string{"1", "2"} {
		if b := sess.Thresholds[load.Reading(line)]; b == nil || *b.Max != 1e9 {
			t.Errorf("line %s is judged by %+v", line, b)
		}
	}
	if w := sess.Preset.Widgets[0]; w.Columns[1].Name != "Traffic" || len(w.Rows) != 2 || len(w.OIDs) != 4 {
		t.Errorf("kept %+v", w)
	}
	for name, change := range map[string]func(w *preset.Widget){
		"an object it does not read":         func(w *preset.Widget) { w.Columns[0].OID = "1.3.6.1.2.1.2.2.1.7.{#}" },
		"a formula it does not compute":      func(w *preset.Widget) { w.Columns[1].Formula = "rate(1.3.6.1.2.1.2.2.1.10.{#})" },
		"a line the device was not bound to": func(w *preset.Widget) { w.Rows = append(w.Rows, preset.Instance{Suffix: "3"}) },
	} {
		if _, err := set(change); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
