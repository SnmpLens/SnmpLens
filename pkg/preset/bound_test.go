package preset

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"SnmpLens/pkg/calc"
)

func switchPorts() Preset {
	return Preset{FormatVersion: 2, Name: "Ports", IntervalSec: 60, Widgets: []Widget{
		{Kind: KindGrid, Title: "State", OIDs: []string{"1.3.6.1.2.1.2.2.1.8.{#}"}, Discover: &Discover{Walk: "1.3.6.1.2.1.31.1.1.1.1"}, Labels: map[string]string{"1": "up"}},
		{Kind: KindChart, Title: "Use", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Calcs: []Calc{{Name: "in", Formula: "rate(1.3.6.1.2.1.2.2.1.10.{#}) * 8"}},
			Discover: &Discover{Walk: "1.3.6.1.2.1.31.1.1.1.1", Max: 2}},
		{Kind: KindTable, Title: "All", Columns: []Column{{Name: "In", Formula: "rate(1.3.6.1.2.1.2.2.1.10.{#}) * 8"}, {Name: "State", OID: "1.3.6.1.2.1.2.2.1.8.{#}"}},
			Discover: &Discover{Walk: "1.3.6.1.2.1.31.1.1.1.1"}},
		{Kind: KindValue, Title: "Load", Calcs: []Calc{{Formula: "1.3.6.1.4.1.2021.10.1.5.1 / 100"}}},
	}}
}

// bind is what binding does of a preset, once the device has been walked.
func bind(p Preset, rows []Instance) (Preset, []calc.Value) {
	found := map[int][]Instance{}
	for i := range p.Widgets {
		found[i] = rows
	}
	return Materialise(Expand(p, found))
}

// A dashboard bound and unbound is the preset it was bound from, so one saved
// from a dashboard finds the ports of the next switch.
func TestAnUnboundDashboardIsThePresetItWasBoundFrom(t *testing.T) {
	bound, values := bind(switchPorts(), []Instance{{Suffix: "1", Label: "Gi0/1"}, {Suffix: "2", Label: "Gi0/2"}, {Suffix: "3", Label: "Gi0/3"}})
	got := Unbind(bound, values, true)
	want := switchPorts()
	want.Widgets[3].Calcs[0].Name = "Load" // the title it went by
	if !reflect.DeepEqual(got, want) {
		a, _ := json.MarshalIndent(got, "", " ")
		t.Errorf("came back as %s", a)
	}
	if errs := Validate(got); len(errs) > 0 {
		t.Errorf("which is refused: %v", errs)
	}
}

// Written out for its own device, every reading is there under its name.
func TestADashboardIsWrittenOutForItsDevice(t *testing.T) {
	called := map[string]string{"1.3.1": "Gi0/1", "1.3.2": strings.Repeat("a", 200) + "\x00"}
	bound, values := bind(switchPorts(), InstancesFrom("1.3", []string{"1.3.1", "1.3.2"}, func(oid string) string { return called[oid] }))
	p := Unbind(bound, values, false)
	if errs := Validate(p); len(errs) > 0 {
		t.Fatalf("refused: %v", errs)
	}
	if HasDiscovery(p) {
		t.Error("something is still to be discovered")
	}
	if w := p.Widgets[0]; len(w.OIDs) != 2 || w.OIDLabels["1.3.6.1.2.1.2.2.1.8.1"] != "Gi0/1" {
		t.Errorf("the grid: %+v", w)
	}
	if w := p.Widgets[1]; len(w.OIDs) != 1 || len(w.Calcs) != 2 || w.Calcs[0] != (Calc{Name: "Gi0/1 in", Formula: "rate(1.3.6.1.2.1.2.2.1.10.1) * 8"}) || w.OIDLabels != nil {
		t.Errorf("the chart: %+v", w)
	}
	if w := p.Widgets[2]; len(w.Rows) != 2 || w.OIDs != nil {
		t.Errorf("the table: %+v", w)
	}
	for _, w := range p.Widgets {
		if w.From != nil {
			t.Errorf("%s says what it was bound from", w.Title)
		}
	}
	again, _ := Materialise(p)
	if !reflect.DeepEqual(PollOIDs(again), PollOIDs(bound)) {
		t.Errorf("bound again it polls %v, and polled %v", PollOIDs(again), PollOIDs(bound))
	}
}

// Rows a person ticked are this device's: elsewhere, port 3 is another port.
func TestChosenRowsStayTheDevices(t *testing.T) {
	w := switchPorts().Widgets[0]
	bound, values := Materialise(Preset{FormatVersion: 2, Name: "x", IntervalSec: 60, Widgets: []Widget{ExpandChosen(w, []Instance{{Suffix: "3", Label: "Gi0/3"}})}})
	p := Unbind(bound, values, true)
	if w := p.Widgets[0]; w.Discover != nil || len(w.OIDs) != 1 || w.OIDs[0] != "1.3.6.1.2.1.2.2.1.8.3" {
		t.Errorf("anywhere it is %+v", w)
	}
}

// What it was bound from is the binding's to say, not a file's.
func TestAFileDoesNotSayWhatItWasBoundFrom(t *testing.T) {
	p := switchPorts()
	p.Widgets[0].From, p.Widgets[0].Part = &From{OIDs: []string{"1.3"}}, 4
	data, _ := json.Marshal(p)
	if got, errs := Parse(data); len(errs) > 0 || got.Widgets[0].From != nil || got.Widgets[0].Part != 0 {
		t.Errorf("read as %+v, %v", got.Widgets[0], errs)
	}
}

func TestSettle(t *testing.T) {
	bound, values := bind(switchPorts(), []Instance{{Suffix: "1", Label: "Gi0/1"}, {Suffix: "2", Label: "Gi0/2"}})
	widgets, kept, err := Settle(bound.Widgets, values)
	if err != nil || !reflect.DeepEqual(widgets, bound.Widgets) || !reflect.DeepEqual(kept, values) {
		t.Errorf("settled again: %v\n%+v\n%+v", err, kept, values)
	}
	// Without the chart and the table, their values go.
	if _, kept, err = Settle(bound.Widgets[3:], values); err != nil || len(kept) != 1 || kept[0].Name != "Load" {
		t.Errorf("the load alone computes %+v, %v", kept, err)
	}
	if _, _, err = Settle(bound.Widgets[3:], nil); err == nil {
		t.Error("a value nobody computes was accepted")
	}
}
