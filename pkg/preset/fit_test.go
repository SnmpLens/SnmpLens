package preset

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/calc"
)

func TestAModelIsForTheDevicesItSaysTheMostOf(t *testing.T) {
	has := func(oids ...string) func(string) bool {
		return func(oid string) bool { return slices.Contains(oids, oid) }
	}
	catalyst := Device{SysObjectID: ".1.3.6.1.4.1.9.1.716", Kind: DeviceSwitch, Answers: has("1.3.6.1.2.1.31.1.1.1.6", "1.3.6.1.4.1.9.9.109.1.1.1.1.7")}
	for name, c := range map[string]struct {
		match  Match
		points int
		fits   bool
	}{
		"nothing said":            {Match{Vendor: "Cisco"}, 0, false},
		"its maker":               {Match{SysObjectIDPrefix: []string{"1.3.6.1.4.1.9"}}, 1, true},
		"its very model":          {Match{SysObjectIDPrefix: []string{"1.3.6.1.4.1.11", "1.3.6.1.4.1.9.1.716"}}, 3, true},
		"another maker":           {Match{SysObjectIDPrefix: []string{"1.3.6.1.4.1.91"}}, 0, false},
		"what it is":              {Match{Kinds: []string{DeviceRouter, DeviceSwitch}}, 1, true},
		"what it is not":          {Match{Kinds: []string{DeviceHost}, Answers: []string{"1.3.6.1.2.1.31.1.1.1.6"}}, 0, false},
		"what it answers":         {Match{Kinds: []string{DeviceSwitch}, Answers: []string{".1.3.6.1.2.1.31.1.1.1.6"}}, 2, true},
		"one thing it has not":    {Match{Answers: []string{"1.3.6.1.2.1.31.1.1.1.6", "1.3.6.1.2.1.33.1.2.1.0"}}, 0, false},
		"its maker, and too much": {Match{SysObjectIDPrefix: []string{"1.3.6.1.4.1.9"}, Kinds: []string{DeviceHost}}, 0, false},
	} {
		if points, fits := Fit(c.match, catalyst); points != c.points || fits != c.fits {
			t.Errorf("%s: %d points, %v; want %d, %v", name, points, fits, c.points, c.fits)
		}
	}
	if _, fits := Fit(Match{Answers: []string{"1.3.6.1"}}, Device{}); fits {
		t.Error("a device that was asked nothing fits")
	}
}

const ifType, ifName = "1.3.6.1.2.1.2.2.1.3", "1.3.6.1.2.1.31.1.1.1.1"

func TestTheRowsAreThoseAModelIsAbout(t *testing.T) {
	found := []Instance{{"1", "Vl1"}, {"9", "Gi0/1"}, {"10", "Gi0/2"}, {"11", "Null0"}, {"12", "/snap/core/1"}, {"13", "/snap"}}
	other := []Instance{{"1", "53"}, {"9", "6"}, {"10", "6"}, {"12", ".1.3.6"}, {"13", "6"}}
	names := func(d Discover) string {
		var out []string
		for _, in := range d.Rows(found, other) {
			out = append(out, in.Label)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		d    Discover
		want string
	}{
		{Discover{}, "Vl1 Gi0/1 Gi0/2 Null0 /snap/core/1 /snap"},
		{Discover{Where: &Where{Column: ifType, Is: []string{"6", "117"}}}, "Gi0/1 Gi0/2 /snap"},
		{Discover{Where: &Where{Column: ifType, Not: []string{"53"}}}, "Gi0/1 Gi0/2 /snap/core/1 /snap"},
		{Discover{Where: &Where{Column: ifType, Is: []string{"1.3.6"}}}, "/snap/core/1"},
		{Discover{Skip: []string{"/snap/*", "Null0"}}, "Vl1 Gi0/1 Gi0/2 /snap"},
		{Discover{Where: &Where{Column: ifType, Is: []string{"6"}}, Skip: []string{"Gi*"}}, "/snap"},
	} {
		if got := names(c.d); got != c.want {
			t.Errorf("%+v keeps %q, want %q", c.d, got, c.want)
		}
	}
	p := Preset{Widgets: []Widget{{Discover: &Discover{Walk: ifName, Where: &Where{Column: "." + ifType, Is: []string{"6"}}}}}}
	if got := DiscoveryWalks(p); !reflect.DeepEqual(got, []string{ifType, ifName}) {
		t.Errorf("it walks %v", got)
	}
}

const (
	hrLoad   = "1.3.6.1.2.1.25.3.3.1.2"
	ciscoCPU = "1.3.6.1.4.1.9.9.109.1.1.1.1.7"
	hpCPU    = "1.3.6.1.4.1.11.2.14.11.5.1.9.6.1.0"
)

// aModel has two ways of reading a processor, and a sensor that may not be there.
func aModel() Preset {
	return Preset{FormatVersion: 3, Name: "Switch", IntervalSec: 60, Widgets: []Widget{
		{Kind: KindValue, Title: "Uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}},
		{Kind: KindGauge, Title: "Processor", Unit: "%", Variant: "processor", Layout: &Layout{X: 0, Y: 1, W: 4}, Threshold: &Threshold{Max: new(90.0)},
			Calcs: []Calc{{Formula: "max(" + ciscoCPU + ".{#})"}}, Discover: &Discover{Walk: ciscoCPU, Together: true}},
		{Kind: KindGauge, Title: "Processor", Unit: "%", Variant: "processor", Layout: &Layout{X: 0, Y: 1, W: 4}, Threshold: &Threshold{Max: new(90.0)},
			OIDs: []string{hpCPU}},
		{Kind: KindGrid, Title: "Temperature", Unit: "°C", Variant: "temperature",
			OIDs: []string{"1.3.6.1.4.1.9.9.13.1.3.1.3.{#}"}, Discover: &Discover{Walk: "1.3.6.1.4.1.9.9.13.1.3.1.2"}},
	}}
}

func TestADeviceKeepsTheFirstVariantItAnswers(t *testing.T) {
	p := aModel()
	if errs := Validate(p); len(errs) > 0 {
		t.Fatalf("refused: %v", errs)
	}
	if c := Estimate(p); c.OIDs != 1+calc.MaxOIDs+MaxDiscoveredPerWidget || c.Alerting != 1 {
		t.Errorf("it is said to cost %+v", c)
	}
	titles := func(p Preset) (out []string) {
		for _, w := range p.Widgets {
			out = append(out, w.Title+" "+strings.Join(append(slices.Clone(w.OIDs), formulas(w)...), " "))
		}
		return out
	}
	cisco := Expand(p, map[int][]Instance{1: {{"1", "12"}, {"3", "40"}}, 3: {{"1", "Inlet"}, {"2", "Outlet"}}})
	if got := VariantReadings(cisco); len(got) != 5 || slices.Contains(got, "1.3.6.1.2.1.1.3.0") {
		t.Errorf("the device is asked for %v", got)
	}
	got := Choose(cisco, func(oid string) bool { return oid != hpCPU && !strings.HasSuffix(oid, "3.1.3.2") })
	if want := []string{"Uptime 1.3.6.1.2.1.1.3.0", "Processor max(" + ciscoCPU + ".1, " + ciscoCPU + ".3)", "Temperature 1.3.6.1.4.1.9.9.13.1.3.1.3.1"}; !reflect.DeepEqual(titles(got), want) {
		t.Errorf("a Cisco has %q", titles(got))
	}
	if errs := Validate(got); len(errs) > 0 {
		t.Errorf("what it is bound as is refused: %v", errs)
	}
	bound, values := Materialise(got)
	if len(values) != 1 || values[0].Name != "Processor" || bound.Widgets[1].OIDLabels[values[0].Key] != "Processor" {
		t.Errorf("its processor is %+v", values)
	}
	// Two processors more, and it is the value it was.
	more, _ := Materialise(Choose(Expand(p, map[int][]Instance{1: {{"1", ""}, {"3", ""}, {"7", ""}}}), func(string) bool { return true }))
	if more.Widgets[1].OIDs[0] != values[0].Key {
		t.Error("its key follows how many processors there are")
	}

	hp := Choose(Expand(p, nil), func(oid string) bool { return oid == hpCPU })
	if want := []string{"Uptime 1.3.6.1.2.1.1.3.0", "Processor " + hpCPU}; !reflect.DeepEqual(titles(hp), want) {
		t.Errorf("an HP has %q", titles(hp))
	}
	if none := Choose(Expand(p, nil), func(string) bool { return false }); len(none.Widgets) != 1 {
		t.Errorf("a device that answers none has %q", titles(none))
	}
}

func formulas(w Widget) (out []string) {
	for _, c := range w.Calcs {
		out = append(out, c.Formula)
	}
	return out
}

func TestATableVariantKeepsTheRowsAnswered(t *testing.T) {
	w := Widget{Kind: KindTable, Title: "Fans", Variant: "fans", Columns: []Column{{Name: "State", OID: "1.3.6.1.4.1.9.1.{#}"}, {Name: "Twice", Formula: "1.3.6.1.4.1.9.2.{#} * 2"}},
		Rows: []Instance{{"1", "a"}, {"2", "b"}, {"3", "c"}}}
	got := Choose(Preset{Widgets: []Widget{w}}, func(oid string) bool { return oid == "1.3.6.1.4.1.9.1.1" || oid == "1.3.6.1.4.1.9.2.3" })
	if len(got.Widgets) != 1 || !reflect.DeepEqual(got.Widgets[0].Rows, []Instance{{"1", "a"}, {"3", "c"}}) {
		t.Errorf("kept %+v", got.Widgets)
	}
	if got := Choose(Preset{Widgets: []Widget{w}}, func(string) bool { return false }); len(got.Widgets) != 0 {
		t.Errorf("a table nobody fills stays: %+v", got.Widgets)
	}
}

func TestOneValueIsMadeOfAsManyRowsAsAFormulaReads(t *testing.T) {
	var rows []Instance
	for i := range 200 {
		rows = append(rows, Instance{Suffix: "1" + strings.Repeat("0", i%3) + string(rune('1'+i%9)) + "." + strings.Repeat("1.", i%5) + "7", Label: "9"})
	}
	w := Widget{Kind: KindValue, Title: "Processor", Calcs: []Calc{{Formula: "mean(" + hrLoad + ".{#} / " + ciscoCPU + ".{#})"}}, Discover: &Discover{Walk: hrLoad, Together: true}}
	got := ExpandWidget(w, rows)
	if n := strings.Count(got.Calcs[0].Formula, "/"); n != calc.MaxOIDs/2 {
		t.Errorf("it is made of %d rows, want half of what a formula reads", n)
	}
	if errs := Validate(Preset{FormatVersion: 3, Name: "x", IntervalSec: 60, Widgets: []Widget{got}}); len(errs) > 0 {
		t.Errorf("%v", errs)
	}
	if got := ExpandWidget(w, nil); len(got.readings()) != 0 {
		t.Errorf("no row makes %v", got.readings())
	}
}

func TestWhatAModelSaysNeedsAVersionThatReadsIt(t *testing.T) {
	plain := Widget{Kind: KindGrid, Title: "x", OIDs: []string{"1.3.6.1.2.1.2.2.1.8.{#}"}, Discover: &Discover{Walk: ifName}}
	for name, change := range map[string]func(*Widget){
		"variant": func(w *Widget) { w.Variant = "a" },
		"where":   func(w *Widget) { w.Discover.Where = &Where{Column: ifType, Is: []string{"6"}} },
		"skip":    func(w *Widget) { w.Discover.Skip = []string{"lo"} },
		"together": func(w *Widget) {
			w.OIDs, w.Calcs, w.Discover.Together = nil, []Calc{{Formula: "max(1.3.6.1.2.{#})"}}, true
		},
		"mean":  func(w *Widget) { w.OIDs, w.Calcs = nil, []Calc{{Formula: "mean(1.3.6.1.2.{#}, 2)"}} },
		"pow10": func(w *Widget) { w.OIDs, w.Calcs = nil, []Calc{{Formula: "1.3.6.1.2.{#} / pow10(1.3.6.1.3.{#})"}} },
		"max":   func(w *Widget) { w.OIDs, w.Calcs = nil, []Calc{{Formula: "max(1.3.6.1.2.{#}, 1, 2)"}} },
	} {
		w := plain
		d := *plain.Discover
		w.Discover = &d
		change(&w)
		p := Preset{FormatVersion: 3, Name: "x", IntervalSec: 60, Widgets: []Widget{w}}
		if errs := Validate(p); len(errs) > 0 {
			t.Errorf("%s: %v", name, errs)
		}
		if Needed(p) != 3 {
			t.Errorf("%s: written in format %d", name, Needed(p))
		}
		p.FormatVersion = 2
		errs := Validate(p)
		if len(errs) != 1 || errs[0].Message != "preset.err.fieldNeedsVersion" || errs[0].Args["field"] != name {
			t.Errorf("%s in format 2: %v", name, errs)
		}
	}
	one := Preset{Widgets: []Widget{plain}}
	if Needed(one) != 1 {
		t.Errorf("a grid needs format %d", Needed(one))
	}
	one.Widgets = append(one.Widgets, Widget{Kind: KindGrid, Calcs: []Calc{{Formula: "max(1.3.6.1, 2)"}}})
	if Needed(one) != 2 {
		t.Errorf("a computed value needs format %d", Needed(one))
	}
	one.Widgets[1] = Widget{Kind: KindRanking}
	if Needed(one) != 2 {
		t.Errorf("a ranking needs format %d", Needed(one))
	}
}

func TestWhatAModelSaysIsChecked(t *testing.T) {
	refused := func(why, field string, change func(*Preset)) {
		t.Helper()
		p := aModel()
		data, _ := json.Marshal(p)
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		change(&p)
		if errs := Validate(p); !has(errs, field) {
			t.Errorf("%s is accepted: %s", why, fieldsOf(errs))
		}
	}
	refused("a name for an OID", "match.answers[0]", func(p *Preset) { p.Match.Answers = []string{"ifIndex"} })
	refused("a question of thirty", "match.answers", func(p *Preset) { p.Match.Answers = slices.Repeat([]string{"1.3.6.1"}, 30) })
	refused("a kind nobody knows", "match.kinds[1]", func(p *Preset) { p.Match.Kinds = []string{DeviceSwitch, "toaster"} })
	refused("a column that is none", "widgets[1].discover.where.column", func(p *Preset) { p.Widgets[1].Discover.Where = &Where{Column: "x", Is: []string{"1"}} })
	refused("a condition without a value", "widgets[1].discover.where", func(p *Preset) { p.Widgets[1].Discover.Where = &Where{Column: ifType} })
	refused("everything left out", "widgets[1].discover.skip[1]", func(p *Preset) { p.Widgets[1].Discover.Skip = []string{"lo", "*"} })
	refused("a row outside of max", "widgets[1].calcs[0].formula", func(p *Preset) { p.Widgets[1].Calcs[0].Formula = "max(" + ciscoCPU + ".{#}) + " + ciscoCPU + ".{#}" })
	refused("a row's own object", "widgets[1].oids[0]", func(p *Preset) { p.Widgets[1].OIDs = []string{ciscoCPU + ".{#}"} })
	refused("a row called by nothing there is", "widgets[1].discover.named", func(p *Preset) { p.Widgets[1].Discover.Named = "name" })
	refused("a table in one value", "widgets[1].discover.together", func(p *Preset) {
		p.Widgets[1].Kind, p.Widgets[1].Calcs, p.Widgets[1].Threshold = KindTable, nil, nil
		p.Widgets[1].Columns = []Column{{Name: "a", OID: ciscoCPU + ".{#}"}}
	})
	refused("too many ways of one thing", "widgets", func(p *Preset) { p.Widgets = slices.Repeat([]Widget{p.Widgets[1]}, maxWritten+1) })
	refused("too many widgets", "widgets", func(p *Preset) {
		w := p.Widgets[1]
		w.Variant, w.Layout = "", nil
		p.Widgets = slices.Repeat([]Widget{w}, MaxWidgets+1)
	})
	refused("two widgets in one place", "widgets[2].layout", func(p *Preset) { p.Widgets[2].Variant = "other" })
}
