package preset

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func portsTable() Preset {
	limit := 90.0
	return Preset{FormatVersion: 2, Name: "Ports", IntervalSec: 60, Widgets: []Widget{{
		Kind: KindTable, Title: "Ports", Discover: &Discover{Walk: "1.3.6.1.2.1.31.1.1.1.1"},
		Columns: []Column{
			{Name: "State", OID: ".1.3.6.1.2.1.2.2.1.8.{#}", Labels: map[string]string{"1": "up", "2": "down"}},
			{Name: "In", Formula: "rate(1.3.6.1.2.1.31.1.1.1.6.{#}) * 8 / (1.3.6.1.2.1.31.1.1.1.15.{#} * 1000000) * 100",
				Unit: "%", Bar: true, Threshold: &Threshold{Max: &limit}},
		},
	}}}
}

// A table is a line per instance the walk found and a cell per column, each a
// reading the session has like any other: what is polled, stored, watched and
// drawn agree on its name.
func TestATableIsItsLinesTimesItsColumns(t *testing.T) {
	p := portsTable()
	if errs := Validate(p); len(errs) > 0 {
		t.Fatal(errs)
	}
	if c := Estimate(p); c.OIDs != 3*MaxDiscoveredPerWidget || c.Discovered != c.OIDs || c.Watched != MaxDiscoveredPerWidget {
		t.Errorf("before the walk: %+v", c)
	}

	found := []Instance{{"1", "Gi0/1"}, {"10101", "Gi0/2"}}
	p = Expand(p, map[int][]Instance{0: found})
	if errs := Validate(p); len(errs) > 0 {
		t.Fatal("expanded:", errs)
	}
	if c := Estimate(p); c.OIDs != 6 || c.Discovered != 0 || c.Watched != 2 {
		t.Errorf("after the walk: %+v", c)
	}

	p, values := Materialise(p)
	w := p.Widgets[0]
	if len(w.OIDs) != 4 || w.OIDs[0] != "1.3.6.1.2.1.2.2.1.8.1" || w.OIDs[2] != "1.3.6.1.2.1.2.2.1.8.10101" {
		t.Fatalf("the cells are %q", w.OIDs)
	}
	if len(values) != 2 || values[1].Key != w.OIDs[3] || values[1].Name != "Gi0/2 In" || values[1].Unit != "%" ||
		strings.Contains(values[1].Formula, "{#}") || !strings.Contains(values[1].Formula, ".6.10101)") {
		t.Errorf("the session computes %+v", values)
	}
	if polled := PollOIDs(p); !slices.Equal(polled, []string{"1.3.6.1.2.1.2.2.1.8.1", "1.3.6.1.2.1.2.2.1.8.10101"}) {
		t.Errorf("what is polled and shown is %q", polled)
	}
	if bands := ThresholdsFor(p); len(bands) != 2 || *bands[w.OIDs[1]].Max != 90 {
		t.Errorf("the bands are %+v", bands)
	}
	// Bound, it is still a table whose cells are worked out of its columns.
	if errs := CheckDrawing(p.Widgets); len(errs) > 0 {
		t.Error(errs)
	}
	if by := ReadBy(w); !slices.Equal(by[4:], w.OIDs) {
		t.Errorf("a bound table reads %q", by)
	}
}

// An instance is not always one number: ipNetToMediaTable's is five.
func TestATableTakesLinesWrittenByHand(t *testing.T) {
	p := portsTable()
	w := &p.Widgets[0]
	w.Discover, w.Rows = nil, []Instance{{"1.10.0.0.1", "gateway"}}
	if errs := Validate(p); len(errs) > 0 {
		t.Fatal(errs)
	}
	if HasDiscovery(p) {
		t.Error("a table with its lines written wants a walk")
	}
	m, _ := Materialise(p)
	if got := m.Widgets[0].OIDs[0]; got != "1.3.6.1.2.1.2.2.1.8.1.10.0.0.1" {
		t.Errorf("the first cell is %s", got)
	}
}

func TestATableThatCannotBeDrawnIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Widget)
		field  string
	}{
		"no column":           {func(w *Widget) { w.Columns = nil }, "widgets[0].columns"},
		"nine columns":        {func(w *Widget) { w.Columns = slices.Repeat(w.Columns[:1], 9) }, "widgets[0].columns"},
		"no line":             {func(w *Widget) { w.Discover = nil }, "widgets[0].rows"},
		"lines twice":         {func(w *Widget) { w.Rows = []Instance{{"1", ""}} }, "widgets[0].rows"},
		"a line that is none": {func(w *Widget) { w.Discover, w.Rows = nil, []Instance{{"1; drop", ""}} }, "widgets[0].rows[0].suffix"},
		"OIDs of its own":     {func(w *Widget) { w.OIDs = []string{"1.3.6.1.2.1.1.3.0"} }, "widgets[0].oids"},
		"a column with both":  {func(w *Widget) { w.Columns[0].Formula = "1.3.6.1.{#}" }, "widgets[0].columns[0]"},
		"a column of one":     {func(w *Widget) { w.Columns[0].OID = "1.3.6.1.2.1.1.3.0" }, "widgets[0].columns[0]"},
		"a column named so":   {func(w *Widget) { w.Columns[0].OID = "ifOperStatus.{#}" }, "widgets[0].columns[0].oid"},
		"a column unnamed":    {func(w *Widget) { w.Columns[0].Name = " " }, "widgets[0].columns[0].name"},
		"a formula that is none": {func(w *Widget) { w.Columns[1].Formula = "rate(1.3.6.1.{#}" },
			"widgets[0].columns[1].formula"},
		"a colour that is none": {func(w *Widget) { w.Columns[0].States = map[string]string{"1": "blue"} }, "widgets[0].columns[0].states.1"},
		"a band of the widget":  {func(w *Widget) { w.Threshold = &Threshold{Max: new(float64)} }, "widgets[0].threshold"},
	} {
		p := portsTable()
		c.change(&p.Widgets[0])
		if errs := Validate(p); !slices.ContainsFunc(errs, func(e Error) bool { return e.Field == c.field }) {
			t.Errorf("%s: %v", name, errs)
		}
	}
	p := valid()
	p.Widgets[0].Columns = portsTable().Widgets[0].Columns
	if errs := Validate(p); !has(errs, "widgets[0].columns") {
		t.Errorf("columns on a %s: %v", p.Widgets[0].Kind, errs)
	}
}

// Two columns, or a column and a chart, that watch one reading differently are
// the question two widgets already were.
func TestATablesBandsAreHeldToTheOthers(t *testing.T) {
	p := portsTable()
	other := 50.0
	p.Widgets = append(p.Widgets, Widget{Kind: KindGrid, Title: "In", Discover: p.Widgets[0].Discover,
		Calcs: []Calc{{Formula: p.Widgets[0].Columns[1].Formula}}, Threshold: &Threshold{Max: &other}})
	found := []Instance{{"1", "Gi0/1"}}
	errs := Validate(Expand(p, map[int][]Instance{0: found, 1: found}))
	if len(errs) != 1 || errs[0].Field != "widgets[1].threshold" || errs[0].Message != "preset.err.thresholdConflict" {
		t.Errorf("%v", errs)
	}
}

// The kinds that ask nothing of the device take nothing to ask, and a preset
// of them alone would be a session that polls nothing.
func TestAKindWithoutReadings(t *testing.T) {
	text := Widget{Kind: KindText, Title: "Notes", Text: "# Who to call\n- the desk\r\n\t1234"}
	p := valid()
	p.FormatVersion = 2
	p.Widgets = append(p.Widgets, text, Widget{Kind: KindEvents, Title: "Events", View: &View{Only: OnlyTraps}})
	if errs := Validate(p); len(errs) > 0 {
		t.Fatal(errs)
	}
	refused := func(name, field string, change func(*Preset)) {
		t.Helper()
		q := p
		q.Widgets = slices.Clone(p.Widgets)
		change(&q)
		if errs := Validate(q); !has(errs, field) {
			t.Errorf("%s: %v", name, errs)
		}
	}
	n := len(p.Widgets)
	refused("events with a reading", "widgets["+string(rune('0'+n-1))+"].oids", func(q *Preset) { q.Widgets[n-1].OIDs = []string{"1.3.6.1.2.1.1.3.0"} })
	refused("nothing to read", "widgets", func(q *Preset) { q.Widgets = q.Widgets[n-2:] })
	refused("a text with nothing in it", "widgets["+string(rune('0'+n-2))+"].text", func(q *Preset) { q.Widgets[n-2].Title, q.Widgets[n-2].Text = "", "\n" })
	refused("a text on another kind", "widgets[0].text", func(q *Preset) { q.Widgets[0].Text = "x" })
	refused("a bell in it", "widgets["+string(rune('0'+n-2))+"].text", func(q *Preset) { q.Widgets[n-2].Text = "\a" })
	refused("a kind older versions do not know", "formatVersion", func(q *Preset) { q.FormatVersion = 1 })
}

func TestTheNewOptionsAreBounded(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	for name, w := range map[string]Widget{
		"a ranking by name":      {Kind: KindRanking, View: &View{Sort: SortName}},
		"a table by its highest": {Kind: KindTable, View: &View{Sort: SortHighest}},
		"a gauge upside down":    {Kind: KindGauge, View: &View{Min: f(100), Max: f(0)}},
		"a goal past all":        {Kind: KindAvailability, View: &View{Goal: f(101)}},
		"no line at all":         {Kind: KindRanking, View: &View{Top: -1}},
		"by its colour":          {Kind: KindRanking, View: &View{By: "colour"}},
		"a shape of its own":     {Kind: KindGauge, View: &View{Shape: "star"}},
	} {
		if errs := checkView("v", w); len(errs) != 1 {
			t.Errorf("%s: %v", name, errs)
		}
	}
	for _, k := range WidgetKinds() {
		for _, s := range SortsOf(k.Kind) {
			if errs := checkView("v", Widget{Kind: k.Kind, View: &View{Sort: s}}); len(errs) > 0 {
				t.Errorf("a %s offers %s and refuses it: %v", k.Kind, s, errs)
			}
		}
		if (len(SortsOf(k.Kind)) > 0) != ViewTakes(k.Kind, "sort") {
			t.Errorf("a %s has orders and no option for them, or the reverse", k.Kind)
		}
		if (k.MaxOIDs > 0) != TakesReadings(k.Kind) {
			t.Errorf("a %s takes %d readings", k.Kind, k.MaxOIDs)
		}
		if _, err := json.Marshal(k); err != nil {
			t.Error(err)
		}
	}
}
