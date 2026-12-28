package preset

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fields(errs []Error) []string {
	var out []string
	for _, e := range errs {
		out = append(out, e.Field+" "+strings.TrimPrefix(e.Message, "preset.err."))
	}
	slices.Sort(out)
	return out
}

// An option on a kind that has no use for it is refused, as a label is: an
// author would wait for something that never comes.
func TestAnOptionIsRefusedWhereItMeansNothing(t *testing.T) {
	two, no := 2, false
	for _, c := range []struct {
		name string
		w    Widget
		want []string
	}{
		{"a chart with everything it takes", Widget{Kind: KindChart, OIDs: []string{"1.3.6.1.2.1.1.3.0"},
			View: &View{Size: SizeLarge, PeriodSec: 86400, Style: StyleBars, Stacked: true, FromZero: &no, Legend: &no, Colours: []int{3}, Decimals: &two}}, nil},
		{"a figure with everything it takes", Widget{Kind: KindValue, OIDs: []string{"1.3.6.1.2.1.1.3.0"},
			View: &View{Size: SizeSmall, PeriodSec: 300, Spark: true, Trend: true, Stats: &[]string{StatAvg, StatP95}, Decimals: &two}}, nil},
		{"a wall with everything it takes", Widget{Kind: KindGrid, OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Labels: map[string]string{"3": "on battery"},
			States: map[string]string{"3": StateWarn}, View: &View{Sort: SortWorst, Problems: true, Size: SizeLarge}}, nil},
		{"a wall that asks for bars", Widget{Kind: KindGrid, OIDs: []string{"1.3.6.1.2.1.1.3.0"}, View: &View{Style: StyleBars, Spark: true}},
			[]string{"widgets[0].view.spark optionNotForKind", "widgets[0].view.style optionNotForKind"}},
		{"words nobody knows", Widget{Kind: KindValue, OIDs: []string{"1.3.6.1.2.1.1.3.0"}, View: &View{Size: "huge", Stats: &[]string{"median", StatAvg, StatAvg}}},
			[]string{"widgets[0].view.size unknownWord", "widgets[0].view.stats[0] unknownWord", "widgets[0].view.stats[2] saidTwice"}},
		{"out of bounds", Widget{Kind: KindChart, OIDs: []string{"1.3.6.1.2.1.1.3.0"}, View: &View{PeriodSec: 60, Colours: []int{9}}},
			[]string{"widgets[0].view.colours[0] outOfRange", "widgets[0].view.periodSec outOfRange"}},
		{"heights added up on a scale of powers", Widget{Kind: KindChart, OIDs: []string{"1.3.6.1.2.1.1.3.0"}, View: &View{Stacked: true, Log: true}},
			[]string{"widgets[0].view.stacked stackedOnLog"}},
		{"colours of states on a chart", Widget{Kind: KindChart, OIDs: []string{"1.3.6.1.2.1.1.3.0"}, States: map[string]string{"1": StateGood}},
			[]string{"widgets[0].states labelsOnlyForStatus"}},
		{"a colour that is none", Widget{Kind: KindStatus, OIDs: []string{"1.3.6.1.2.1.1.3.0"}, States: map[string]string{"1": "purple", "x": StateGood}},
			[]string{"widgets[0].states labelKey", "widgets[0].states.1 unknownWord"}},
	} {
		p := Preset{FormatVersion: 1, Name: "x", IntervalSec: 60, Widgets: []Widget{c.w}}
		if got := fields(Validate(p)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if got := fields(CheckDrawing(p.Widgets)); !slices.Equal(got, c.want) {
			t.Errorf("%s, once bound: %q, want %q", c.name, got, c.want)
		}
	}
}

// A computed value stands under a key where an OID does once it is bound, and
// what is checked of a bound widget does not read it as an OID.
func TestABoundWidgetIsCheckedWithoutItsReadings(t *testing.T) {
	w := Widget{Kind: KindGrid, Title: "Use", OIDs: []string{"calc:0123456789.3"}}
	if errs := CheckDrawing([]Widget{w}); len(errs) > 0 {
		t.Error(errs)
	}
	if errs := CheckDrawing(nil); len(errs) == 0 {
		t.Error("a dashboard of nothing passed")
	}
	w.Title = strings.Repeat("x", MaxTextLen+1)
	if errs := CheckDrawing([]Widget{w}); len(errs) != 1 {
		t.Error(errs)
	}
}

// The first level colours and raises nothing, so the session is not told of it
// and two widgets may put theirs where they like.
func TestAFirstLevelIsNotWatched(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	oid := "1.3.6.1.2.1.25.3.3.1.2.1"
	p := Preset{FormatVersion: 1, Name: "x", IntervalSec: 60, Widgets: []Widget{
		{Kind: KindValue, OIDs: []string{oid}, Threshold: &Threshold{WarnMax: f(70), Max: f(90)}},
		{Kind: KindChart, OIDs: []string{oid}, Threshold: &Threshold{Max: f(90)}},
		{Kind: KindGrid, OIDs: []string{oid}, Threshold: &Threshold{WarnMax: f(50)}},
	}}
	if errs := Validate(p); len(errs) > 0 {
		t.Fatal(errs)
	}
	bands := ThresholdsFor(p)
	if len(bands) != 1 || *bands[oid].Max != 90 {
		t.Errorf("watched: %+v", bands)
	}
	if c := Estimate(p); c.Watched != 1 || c.Alerting != 1 {
		t.Errorf("counted %d watched and %d alerting, want one of each", c.Watched, c.Alerting)
	}
	for name, th := range map[string]Threshold{
		"a first level past the band":  {WarnMax: f(95), Max: f(90)},
		"a first level under the band": {WarnMin: f(5), Min: f(10)},
		"first levels crossed":         {WarnMin: f(50), WarnMax: f(40)},
	} {
		if errs := checkThreshold("t", KindValue, &th, nil); len(errs) != 1 {
			t.Errorf("%s: %v", name, errs)
		}
	}
}

func TestWhatIsAbsentIsFilledIn(t *testing.T) {
	chart, rate := Widget{Kind: KindChart}, Widget{Kind: KindRate}
	d := chart.Drawn()
	if d.Style != StyleArea || d.Size != SizeNormal || !*d.FromZero || !*d.Legend || len(*d.Stats) != 0 {
		t.Errorf("a chart with no option: %+v", d)
	}
	if got := *rate.Drawn().Stats; !slices.Equal(got, []string{StatAvg, StatMax}) {
		t.Errorf("a rate shows %q beside its figure", got)
	}
	rate.View = &View{Stats: &[]string{}}
	if got := *rate.Drawn().Stats; len(got) != 0 {
		t.Errorf("a rate told to show nothing beside its figure shows %q", got)
	}
	for _, c := range []struct{ interval, want int }{{5, 300}, {60, 3600}, {300, 18000}, {86400, MaxPeriodSec}} {
		if got := chart.Period(c.interval); got != c.want {
			t.Errorf("read every %d s, a chart shows %d s, want %d", c.interval, got, c.want)
		}
	}
	chart.View = &View{PeriodSec: 86400}
	if got := chart.Period(5); got != 86400 {
		t.Errorf("a chart told to show a day shows %d s", got)
	}
}

// An option left out is not written: a preset saved from a dashboard nobody
// set is the preset it came from.
func TestNoOptionIsNoField(t *testing.T) {
	for _, f := range []string{"disk-space.json", "switch-ports.json"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "presets", f))
		if err != nil {
			t.Fatal(err)
		}
		p, errs := Parse(raw)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		out, _ := json.Marshal(p)
		if strings.Contains(string(out), `"view"`) || strings.Contains(string(out), `"states"`) {
			t.Errorf("%s written again has options it did not have: %s", f, out)
		}
	}
}

// What an interface offers is what a file may say.
func TestEveryOptionIsForSomeKind(t *testing.T) {
	for _, f := range viewFields {
		if len(f.kinds) == 0 {
			t.Errorf("%s is for no kind", f.name)
		}
		for _, k := range f.kinds {
			if _, known := widgetDoc(k); !known || !ViewTakes(k, f.name) {
				t.Errorf("%s is for %s, which is no kind", f.name, k)
			}
		}
	}
	if ViewTakes(KindMap, "size") || ViewTakes(KindChart, "nothing") {
		t.Error("an option is offered where none is")
	}
}

// The tour is where a person sees what a widget can be, so it shows all of it:
// a kind or an option added here is missing from it until it is put there.
func TestTheTourShowsEveryKindAndOption(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "presets", "widget-tour.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, errs := Parse(raw)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	kinds, options, words := map[string]bool{}, map[string]bool{}, map[string]bool{}
	first := false
	for _, w := range p.Widgets {
		kinds[w.Kind] = true
		v := w.viewOf()
		for _, f := range viewFields {
			options[f.name] = options[f.name] || f.set(v)
		}
		// What is absent is drawn too: a normal size, an area.
		said := []string{"size " + w.Drawn().Size, "style " + w.Drawn().Style, "sort " + v.Sort, "sort " + w.Drawn().Sort,
			w.Kind + "'s shape " + w.Drawn().Shape, w.Kind + "'s by " + w.Drawn().By, "only " + v.Only}
		if v.Stats != nil {
			for _, stat := range *v.Stats {
				said = append(said, "stats "+stat)
			}
		}
		for _, state := range w.States {
			said = append(said, "state "+state)
		}
		for _, word := range said {
			words[word] = true
		}
		first = first || w.Threshold != nil && w.Threshold.WarnMax != nil && w.Threshold.Max != nil
	}
	for _, d := range WidgetKinds() {
		if !kinds[d.Kind] {
			t.Errorf("no widget is a %s", d.Kind)
		}
	}
	for _, f := range viewFields {
		if !options[f.name] {
			t.Errorf("no widget sets %s", f.name)
		}
	}
	for option, list := range ViewWords() {
		// Every kind has a shape and is made by the latest reading when nothing
		// says so, and these mean something of theirs alone.
		if kind := map[string]string{"shape": KindGauge, "by": KindRanking}[option]; kind != "" {
			option = kind + "'s " + option
		}
		for _, word := range list {
			if !words[option+" "+word] {
				t.Errorf("no widget has %s for its %s", word, option)
			}
		}
	}
	if !first {
		t.Error("no widget has a first level and a band")
	}
}
