package native

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/calc"
)

const diskUsed = "1.3.6.1.2.1.25.2.3.1.6.1 / 1.3.6.1.2.1.25.2.3.1.5.1 * 100"

// Each way of the list writes its formula from the objects typed, and one that
// is more than an object is taken whole.
func TestEachWayWritesItsFormula(t *testing.T) {
	for _, c := range []struct {
		way  int
		a, b string
		want string
	}{
		{calcPercent, "a.1", "b.1", "a.1 / b.1 * 100"},
		{calcPercent, "a.1 + c.1", "b.1", "(a.1 + c.1) / b.1 * 100"},
		{calcPercent, "a.1", " ", ""},
		{calcBits, " ifHCInOctets.3 ", "", "rate(ifHCInOctets.3) * 8"},
		{calcSum, "a.1, b.1;c.1", "", "a.1 + b.1 + c.1"},
		{calcSum, "", "", ""},
		{calcDifference, "a.1", "b.1 + c.1", "a.1 - (b.1 + c.1)"},
		{calcFormula, " max(a.1, b.1) ", "left over", "max(a.1, b.1)"},
	} {
		if got := (calcDraft{Way: calcWays[c.way], A: c.a, B: c.b}).written(); got != c.want {
			t.Errorf("%s of %q and %q is %q, want %q", calcWays[c.way], c.a, c.b, got, c.want)
		}
	}
}

// A computed value is written by naming its objects, said to be wrong while it
// is, watched with a band, and polled beside the OIDs or without any.
func TestAComputedValueIsAddedToTheForm(t *testing.T) {
	s := openMonitor(t)
	p := &s.u.monitor
	s.push(&p.addCalc)
	d := p.calc
	if d == nil {
		t.Fatal("no dialog")
	}
	d.a.SetText("hrStorageUsed.1")
	s.frame()
	if d.formula != "" || d.problem != "" {
		t.Errorf("half written: %q, %q", d.formula, d.problem)
	}
	for text, want := range map[string]string{
		"hrStorageSize": `"hrStorageSize" is a column of a table`, "nothing.1": `No loaded MIB defines "nothing.1"`,
	} {
		d.b.SetText(text)
		s.frame()
		if !strings.Contains(d.problem, want) || d.formula != "" {
			t.Errorf("%s: %q, %q", text, d.problem, d.formula)
		}
		s.push(&d.save)
		if p.calc == nil {
			t.Fatalf("%s was added", text)
		}
	}
	d.b.SetText("hrStorageSize.1")
	d.name.SetText("Disk used")
	s.frame()
	if d.formula != diskUsed || d.unit.Text() != "%" {
		t.Errorf("%q in %q", d.formula, d.unit.Text())
	}
	s.push(&d.save)
	if p.calc != nil || len(p.calcs) != 1 {
		t.Fatalf("%d computed values", len(p.calcs))
	}
	p.calcs[0].max.SetText("90")
	p.choose.chips["10.0.0.1"].Click()
	s.push(&p.start)
	s.settle("started", func() bool {
		return slices.ContainsFunc(s.said, func(m string) bool { return strings.Contains(m, "Polling started for Disk used") })
	})
	f := s.app.forms[0]
	want := calc.Value{Key: calc.Key(diskUsed, ""), Name: "Disk used", Formula: diskUsed, Unit: "%"}
	if len(f.OIDs) != 0 || !slices.Equal(f.Calcs, []calc.Value{want}) || f.Thresholds[want.Key] == nil || *f.Thresholds[want.Key].Max != 90 {
		t.Errorf("started %+v", f)
	}

	// Changed, it is the same row, its unit following the way until a person
	// says another.
	s.push(&p.calcs[0].edit)
	d = p.calc
	if d.a.Text() != "hrStorageUsed.1" || d.name.Text() != "Disk used" {
		t.Errorf("opened on %+v", d.draft())
	}
	d.way.Selected = calcSum
	d.a.SetText("tcpInSegs, tcpInSegs.0")
	d.name.SetText("")
	s.frame()
	s.push(&d.save)
	v := s.u.calcValue(p.calcs[0].draft)
	if len(p.calcs) != 1 || v.Formula != "1.3.6.1.2.1.6.10.0 + 1.3.6.1.2.1.6.10.0" || v.Unit != "" || v.Name == "" || strings.Contains(v.Name, "calc:") {
		t.Errorf("changed to %+v", v)
	}
	s.press("⎋", 0)
	s.push(&p.calcs[0].remove)
	if len(p.calcs) != 0 {
		t.Error("it was not taken out")
	}
}

// The form is kept as it was left, the computed values with their bands, and
// one that cannot be read is left out rather than refused at the start.
func TestTheFormKeepsItsComputedValues(t *testing.T) {
	p := &monitorPage{}
	p.ensure()
	c := newPollCalc(calcDraft{Way: "percent", A: "hrStorageUsed.1", B: "hrStorageSize.1", Name: "Disk used", Unit: "%", Formula: diskUsed})
	c.max.SetText("90")
	c.forSeconds.SetText("60")
	p.calcs = []*pollCalc{c, newPollCalc(calcDraft{Way: "formula", A: "1 +", Formula: "1 +"})}
	doc := readMonitorDoc(`{"form":{"pollOids":["1.2.3"],"mine":1},"other":2}`)
	doc.form = p.formOf()
	again := readMonitorDoc(doc.text())
	q := &monitorPage{}
	q.restoreForm(again.form)
	if len(q.calcs) != 1 || q.calcs[0].draft != c.draft {
		t.Fatalf("%+v", q.calcs)
	}
	if th := q.calcs[0].threshold(); th == nil || *th.Max != 90 || th.ForSeconds != 60 {
		t.Errorf("its band: %+v", th)
	}
	if text := (&monitorDoc{form: (&monitorPage{}).formOf()}).text(); strings.Contains(text, "pollCalcs") {
		t.Errorf("a form without any says so: %s", text)
	}
}
