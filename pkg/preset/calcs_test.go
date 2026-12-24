package preset

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/calc"
)

const (
	usageIn  = "rate(1.3.6.1.2.1.31.1.1.1.6.{#}) * 8 / (1.3.6.1.2.1.31.1.1.1.15.{#} * 1000000) * 100"
	usageOut = "rate(1.3.6.1.2.1.31.1.1.1.10.{#}) * 8 / (1.3.6.1.2.1.31.1.1.1.15.{#} * 1000000) * 100"
)

// usage is two grids of the same ports, what comes in and what goes out, and a
// chart of both for the first of them.
func usage() Preset {
	most := 90.0
	walk := &Discover{Walk: "1.3.6.1.2.1.31.1.1.1.1", Max: 48}
	return Preset{FormatVersion: 2, Name: "Usage", IntervalSec: 60, Widgets: []Widget{
		{Kind: KindGrid, Title: "In", Unit: "%", Discover: walk, Calcs: []Calc{{Formula: usageIn}}, Threshold: &Threshold{Max: &most}},
		{Kind: KindGrid, Title: "Out", Unit: "%", Discover: walk, Calcs: []Calc{{Formula: usageOut}}},
		{Kind: KindChart, Title: "Use", Unit: "%", Discover: walk, Calcs: []Calc{{Name: "in", Formula: usageIn}, {Name: "out", Formula: usageOut}}},
		{Kind: KindValue, Title: "Memory", Unit: "%", Calcs: []Calc{{Formula: "1.3.6.1.4.1.2021.4.6.0 / 1.3.6.1.4.1.2021.4.5.0 * 100"}}},
	}}
}

func TestAComputedValueIsAWidgetsReading(t *testing.T) {
	p := usage()
	if errs := Validate(p); len(errs) != 0 {
		t.Fatalf("refused: %v", errs)
	}
	// Two counters and a speed a port, which both grids divide by, and the
	// memory's two objects.
	c := Estimate(p)
	if c.OIDs != 3*48+2 || c.Discovered != 3*48 || c.Watched != 48 || c.Alerting != 48 {
		t.Errorf("cost %+v", c)
	}

	found := []Instance{{Suffix: "10101", Label: "Gi1/0/1"}, {Suffix: "10102"}}
	e := Expand(p, map[int][]Instance{0: found, 1: found, 2: found})
	if errs := Validate(e); len(errs) != 0 {
		t.Fatalf("refused once expanded: %v", errs)
	}
	if c := Estimate(e); c.OIDs != 3*2+2 || c.Discovered != 0 || c.Watched != 2 {
		t.Errorf("cost once expanded %+v", c)
	}

	m, values := Materialise(e)
	in1, out1, in2 := calc.Key(usageIn, "10101"), calc.Key(usageOut, "10101"), calc.Key(usageIn, "10102")
	memory := calc.Key(p.Widgets[3].Calcs[0].Formula, "")
	if !slices.Equal(m.Widgets[0].OIDs, []string{in1, in2}) || !slices.Equal(m.Widgets[2].OIDs, []string{in1, out1, in2, calc.Key(usageOut, "10102")}) ||
		!slices.Equal(m.Widgets[3].OIDs, []string{memory}) {
		t.Fatalf("widgets show %v, %v and %v", m.Widgets[0].OIDs, m.Widgets[2].OIDs, m.Widgets[3].OIDs)
	}
	if got := []string{m.Widgets[0].OIDLabels[in1], m.Widgets[0].OIDLabels[in2], m.Widgets[2].OIDLabels[out1], m.Widgets[3].OIDLabels[memory]}; !slices.Equal(got, []string{"Gi1/0/1", "10102", "Gi1/0/1 out", "Memory"}) {
		t.Errorf("called %q", got)
	}
	// The same share in a grid and in the chart is computed once, and an alert
	// says which port and what of it.
	if len(values) != 5 || values[0] != (calc.Value{Key: in1, Name: "Gi1/0/1 In", Unit: "%", Formula: strings.ReplaceAll(usageIn, "{#}", "10101")}) {
		t.Errorf("computes %+v", values)
	}
	for _, v := range values {
		if _, err := calc.Parse(v.Formula); err != nil {
			t.Errorf("%s: %v", v.Name, err)
		}
	}
	// What only a formula reads is not among what the session shows.
	if oids := PollOIDs(m); len(oids) != 0 {
		t.Errorf("shows %v", oids)
	}
	bands := ThresholdsFor(m)
	if len(bands) != 2 || bands[in2].Max == nil {
		t.Errorf("bands %v", bands)
	}
	// The preset itself is as it was: another device is bound from it next.
	if !reflect.DeepEqual(p, usage()) {
		t.Error("expanding changed the preset")
	}
}

func TestAComputedValueSharesItsWidget(t *testing.T) {
	const load, count = "1.3.6.1.2.1.25.3.3.1.2.{#}", "1.3.6.1.2.1.25.1.6.0"
	w := Widget{Kind: KindChart, Title: "Load", Discover: &Discover{Walk: "1.3.6.1.2.1.25.3.2.1.3"},
		OIDs: []string{load, count}, Calcs: []Calc{{Name: "idle", Formula: "100 - " + load}, {Name: "half", Formula: count + " / 2"}}}
	// Eight curves, two of them the fixed ones: three rows of two.
	if n := discoverInstanceLimit(w); n != 3 {
		t.Fatalf("%d rows", n)
	}
	e := ExpandWidget(w, []Instance{{Suffix: "1", Label: "a"}, {Suffix: "2", Label: "b"}})
	m, _ := Materialise(Preset{Widgets: []Widget{e}})
	if got := m.Widgets[0]; len(got.OIDs) != 6 || got.OIDs[2] != count || got.OIDLabels[got.OIDs[3]] != "a idle" || got.OIDLabels[got.OIDs[5]] != "half" ||
		got.OIDLabels["1.3.6.1.2.1.25.3.3.1.2.1"] != "a" {
		t.Errorf("%v, %v", got.OIDs, got.OIDLabels)
	}

	// Found by the column it shows, a row is not called by the load it had.
	w.Discover.Walk = "1.3.6.1.2.1.25.3.3.1.2"
	e = ExpandWidget(w, []Instance{{Suffix: "1", Label: "12"}, {Suffix: "2", Label: "7"}})
	if got := e.OIDLabels["1.3.6.1.2.1.25.3.3.1.2.1"]; got != "" {
		t.Errorf("the first processor is called %q", got)
	}
}

func TestAComputedValueIsRefused(t *testing.T) {
	const ok = "1.3.6.1.2.1.1.3.0 / 100"
	widget := func(kind string, calcs ...Calc) Preset {
		return Preset{FormatVersion: 2, Name: "x", IntervalSec: 60, Widgets: []Widget{{Kind: kind, Title: "t", Calcs: calcs}}}
	}
	old := widget(KindValue, Calc{Formula: ok})
	old.FormatVersion = 1
	bands := widget(KindValue, Calc{Formula: ok})
	low, high := 1.0, 2.0
	bands.Widgets = append(bands.Widgets, bands.Widgets[0])
	bands.Widgets[0].Threshold, bands.Widgets[1].Threshold = &Threshold{Max: &low}, &Threshold{Max: &high}
	useless := widget(KindGrid, Calc{Formula: ok})
	useless.Widgets[0].Discover = &Discover{Walk: "1.3.6.1.2.1.2.2.1.2"}

	for name, c := range map[string]struct {
		p              Preset
		field, message string
	}{
		"a version that has none":  {old, "formatVersion", "preset.err.calcsNeedVersion"},
		"a rate":                   {widget(KindRate, Calc{Formula: ok}), "widgets[0].calcs", "preset.err.calcsNotForKind"},
		"a state":                  {widget(KindStatus, Calc{Formula: ok}), "widgets[0].calcs", "preset.err.calcsNotForKind"},
		"two in a value":           {widget(KindValue, Calc{Name: "a", Formula: ok}, Calc{Name: "b", Formula: ok}), "widgets[0].oids", "preset.err.tooManyForKind"},
		"two that look alike":      {widget(KindChart, Calc{Name: "a", Formula: ok}, Calc{Formula: ok}), "widgets[0].calcs[1].name", "preset.err.missing"},
		"no formula":               {widget(KindValue, Calc{}), "widgets[0].calcs[0].formula", "calc.err.empty"},
		"a formula cut short":      {widget(KindValue, Calc{Formula: "1.3.6.1 +"}), "widgets[0].calcs[0].formula", "calc.err.incomplete"},
		"a row nobody looks for":   {widget(KindValue, Calc{Formula: "1.3.6.1.{#}"}), "widgets[0].oids", "preset.err.placeholderWithoutDiscover"},
		"a search nobody uses":     {useless, "widgets[0].oids", "preset.err.discoverWithoutPlaceholder"},
		"two bands on one formula": {bands, "widgets[1].threshold", "preset.err.thresholdConflict"},
	} {
		errs := Validate(c.p)
		if !slices.ContainsFunc(errs, func(e Error) bool { return e.Field == c.field && e.Message == c.message }) {
			t.Errorf("%s: %+v", name, errs)
		}
	}
}

// A preset without a computed value is still one a version 1 reads.
func TestAPresetWithoutComputedValuesStaysAtOne(t *testing.T) {
	p := valid()
	p.FormatVersion = 1
	if errs := Validate(p); len(errs) != 0 {
		t.Fatalf("refused: %v", errs)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "calcs") {
		t.Errorf("written as %s", b)
	}
}
