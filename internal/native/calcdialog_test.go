package native

import (
	"strings"
	"testing"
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

// A computed value is written by naming its objects, and said to be wrong while it is.
func TestAComputedValueIsWrittenFromItsObjects(t *testing.T) {
	s := newShell(t, 1400)
	var got []calcDraft
	d := newCalcDialog(nil, func(c calcDraft) { got = append(got, c) })
	a := s.u.openWatch()
	a.object = true
	s.frame()
	a.form.calc = d
	s.frame()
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
		if a.form.calc == nil {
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
	if a.form.calc != nil || len(got) != 1 || got[0].Formula != diskUsed || got[0].Name != "Disk used" {
		t.Fatalf("written %+v", got)
	}

	// Opened again it is as it was, its unit following the way until a person says another.
	d = newCalcDialog(&got[0], func(c calcDraft) { got = append(got, c) })
	a.form.calc = d
	s.frame()
	if d.a.Text() != "hrStorageUsed.1" || d.name.Text() != "Disk used" {
		t.Errorf("opened on %+v", d.draft())
	}
	d.way.Selected = calcSum
	d.a.SetText("tcpInSegs, tcpInSegs.0")
	s.frame()
	s.push(&d.save)
	if last := got[len(got)-1]; last.Formula != "1.3.6.1.2.1.6.10.0 + 1.3.6.1.2.1.6.10.0" || last.Unit != "" {
		t.Errorf("changed to %+v", last)
	}
}
