package watch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/traffic"
)

// read is what a value reads: itself, or what its formula does.
func read(t *testing.T, v string) []string {
	t.Helper()
	if _, err := calc.ParseTemplate(v); err != nil {
		t.Fatalf("%s: %v", v, err)
	}
	f, err := calc.Parse(v)
	if err != nil {
		return []string{v}
	}
	return f.OIDs()
}

// portOf is a port that counts all it can, as a device says it.
func portOf(t *testing.T, index int) traffic.Port {
	t.Helper()
	n := func(v float64) traffic.Cell { return traffic.Cell{Num: &v} }
	const x, i = "1.3.6.1.2.1.31.1.1.1.", "1.3.6.1.2.1.2.2.1."
	r := traffic.Read([]traffic.Row{{Index: index, Cells: map[string]traffic.Cell{
		x + "1": {Text: "Gi0/3"}, x + "15": n(1000), x + "6": n(1), x + "10": n(1), x + "7": n(1), x + "11": n(1), i + "8": n(1), i + "14": n(0), i + "20": n(0),
	}}}, time.Now(), nil)
	return traffic.Between(nil, r)[0].Port
}

func TestAValueIsFiledByWhatItIsMadeOf(t *testing.T) {
	port := portOf(t, 3)
	for _, c := range []struct {
		of   string
		unit string
		want Place
	}{
		{"1.3.6.1.2.1.2.2.1.8.3", "", Place{Port, "3", State}},
		{port.UseFormula(false), "%", Place{Port, "3", InUse}},
		{port.UseFormula(true), "%", Place{Port, "3", OutUse}},
		{port.BitsFormula(true), "bit/s", Place{Port, "3", OutBits}},
		{port.ErrorsFormula(false), "%", Place{Port, "3", InErrors}},
		{"1.3.6.1.2.1.25.2.3.1.6.31 / 1.3.6.1.2.1.25.2.3.1.5.31 * 100", "%", Place{Disk, "s31", Used}},
		{"(1.3.6.1.2.1.25.2.3.1.5.31 - 1.3.6.1.2.1.25.2.3.1.6.31) * 1.3.6.1.2.1.25.2.3.1.4.31 / 1000000000", "GB", Place{Disk, "s31", Left}},
		{"(1.3.6.1.2.1.25.3.3.1.2.196608 + 1.3.6.1.2.1.25.3.3.1.2.196609) / 2", "%", Place{Processor, "", Load}},
		{"1.3.6.1.2.1.25.3.3.1.2.196608", "", Place{Processor, "196608", Load}},
		{"100 - 1.3.6.1.4.1.2021.11.11.0", "%", Place{Processor, "", Load}},
		{"1.3.6.1.4.1.2021.10.1.5.1 / 100", "", Place{Processor, "", ""}},
		{"(1.3.6.1.4.1.2021.4.5.0 - 1.3.6.1.4.1.2021.4.6.0) / 1.3.6.1.4.1.2021.4.5.0 * 100", "%", Place{Memory, "", Used}},
		{"1.3.6.1.4.1.9.9.109.1.1.1.1.12.7 / (1.3.6.1.4.1.9.9.109.1.1.1.1.12.7 + 1.3.6.1.4.1.9.9.109.1.1.1.1.13.7) * 100", "%", Place{Memory, "7", Used}},
		{"1.3.6.1.4.1.9.9.109.1.1.1.1.8.7", "%", Place{Processor, "7", Load}},
		{"1.3.6.1.2.1.33.1.2.4.0", "%", Place{Power, "", Charge}},
		{"1.3.6.1.2.1.1.3.0", "", Place{System, "", Uptime}},
		{".1.3.6.1.2.1.1.3.0", "", Place{System, "", Uptime}},
		{"max(1.3.6.1.4.1.2636.3.1.13.1.8.9.1.0.0, 1.3.6.1.4.1.2636.3.1.13.1.8.9.2.0.0)", "%", Place{Processor, "", Load}},
		{"1.3.6.1.4.1.2011.5.25.31.1.1.1.1.11.67108867", "°C", Place{Sensor, "67108867", Temperature}},
		{"1.3.6.1.4.1.25506.2.6.1.1.1.1.8.212", "%", Place{Memory, "212", Used}},
		{"1.3.6.1.4.1.674.10892.5.4.700.20.1.6.1.2 / 10", "°C", Place{Sensor, "t1.2", Temperature}},
		{"1.3.6.1.4.1.674.10892.5.4.700.12.1.5.1.2", "", Place{Sensor, "f1.2", State}},
		{"1.3.6.1.2.1.15.3.1.2.10.0.0.1", "", Place{Routing, "b10.0.0.1", State}},
		{"1.3.6.1.4.1.9.9.402.1.2.1.9.1.7 / 1000", "W", Place{Power, "p1.7", ""}}, // beside the state of the same port
		{"1.3.6.1.2.1.105.1.1.1.6.1.7", "", Place{Power, "p1.7", State}},
		{"1.3.6.1.4.1.6876.4.20.3.1.3.12", "", Place{Sensor, "h12", State}},
		{"1.3.6.1.4.1.12325.1.200.1.3.1.0 / 1.3.6.1.4.1.12325.1.200.1.5.1.0 * 100", "%", Place{System, "", ""}},
		{"1.3.6.1.4.1.99999.1.0", "", Place{Family: Other}},
		{"1.3.6.1.2.1.2.2.10.1", "", Place{Family: Other}}, // begins as a column does, and is none
	} {
		if got := Of(read(t, c.of), c.unit); got != c.want {
			t.Errorf("%s (%s) is filed as %+v, want %+v", c.of, c.unit, got, c.want)
		}
	}
	if got := Of(nil, ""); got.Family != Other {
		t.Errorf("a formula that reads nothing is %+v", got)
	}
}

func TestTheMemoryOfAServerIsNoDisk(t *testing.T) {
	disk := Of([]string{"1.3.6.1.2.1.25.2.3.1.6.1"}, "")
	for name, want := range map[string]Family{
		"Physical memory": Memory, "Physical Memory": Memory, "Virtual memory": Memory, "Swap space": Memory, "Memory buffers": Memory,
		"/": Disk, "/srv/memory": Disk, "C:\\ Label:Memory  Serial Number 1234": Disk, "": Disk,
	} {
		if got := disk.Called(name); got.Family != want || got.Row != "s1" {
			t.Errorf("%q is filed as %+v, want %s", name, got, want)
		}
	}
}

// What the bundled presets read is what most people watch: none of it may end among what
// is not known.
func TestWhatThePresetsReadIsFiled(t *testing.T) {
	files, _ := filepath.Glob("../../presets/*.json")
	if len(files) == 0 {
		t.Fatal("no preset found")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		p, errs := preset.Parse(data)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		for _, w := range p.Widgets {
			w = preset.ExpandWidget(w, []preset.Instance{{Suffix: "7", Label: "seven"}})
			one, _ := preset.Materialise(preset.Preset{Widgets: []preset.Widget{w}})
			values := append([]string{}, one.Widgets[0].OIDs...)
			for _, c := range w.Calcs {
				values = append(values, c.Formula)
			}
			for _, v := range values {
				if calc.IsKey(v) {
					continue
				}
				if got := Of(read(t, v), w.Unit); got.Family == Other {
					t.Errorf("%s, %q: %s is not filed", filepath.Base(file), w.Title, v)
				}
			}
		}
	}
}

func at(v float64) *float64 { return &v }

func TestHowAValueIs(t *testing.T) {
	for _, c := range []struct {
		what   string
		value  *float64
		limits Limits
		raised bool
		want   Condition
	}{
		{"nothing read", nil, Limits{Max: at(90)}, false, Unread},
		{"no limit", at(99), Limits{}, false, Normal},
		{"on its limit", at(90), Limits{Max: at(90)}, false, Normal},
		{"past it, not for long enough yet", at(91), Limits{Max: at(90)}, false, Attention},
		{"past it, and an alert was raised", at(91), Limits{Max: at(90)}, true, Alert},
		{"under the least", at(2), Limits{Min: at(3), Max: at(3)}, false, Attention},
		{"past the first level", at(85), Limits{WarnMax: at(80), Max: at(90)}, false, Attention},
		{"below it", at(79), Limits{WarnMax: at(80), Max: at(90)}, false, Normal},
	} {
		if got := Judge(c.value, c.limits, c.raised); got != c.want {
			t.Errorf("%s: %d, want %d", c.what, got, c.want)
		}
	}
}

func TestWhatADeviceIsToldByIsTheNearestToItsLimit(t *testing.T) {
	for _, c := range []struct {
		value  *float64
		limits Limits
		of     Quantity
		want   float64
		ok     bool
	}{
		{at(45), Limits{Max: at(90)}, InUse, 0.5, true},
		{at(45), Limits{}, InUse, 0.45, true},
		{at(60), Limits{Min: at(30)}, Charge, 0.5, true},
		{at(45), Limits{}, Charge, 0, false},
		{at(1), Limits{}, State, 0, false},
		{nil, Limits{Max: at(90)}, InUse, 0, false},
	} {
		if got, ok := Closeness(c.value, c.limits, c.of); got != c.want || ok != c.ok {
			t.Errorf("%v of %+v: %v, %v, want %v, %v", c.value, c.limits, got, ok, c.want, c.ok)
		}
	}
}
