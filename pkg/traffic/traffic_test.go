package traffic

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/calc"
)

func n(v float64) Cell { return Cell{Num: &v} }

// wide is a port of a recent device: 64-bit counters, its speed in ifHighSpeed.
func wide(index int, name string, mbps, in, out, packets, errors float64) Row {
	return Row{Index: index, Cells: map[string]Cell{
		ifName: {Text: name}, ifDescr: {Text: "long " + name}, ifAlias: {Text: "to " + name},
		ifAdminStatus: n(1), ifOperStatus: n(1), ifHighSpeed: n(mbps), ifSpeed: n(noSpeed),
		wideIn.octets: n(in), wideIn.packets[0]: n(packets), wideIn.packets[1]: n(0), wideIn.packets[2]: n(0), ifInErrors: n(errors),
		wideOut.octets: n(out), wideOut.packets[0]: n(packets), ifOutErrors: n(0),
		narrowIn.octets: n(math.Mod(in, 1<<32)), narrowOut.octets: n(math.Mod(out, 1<<32)),
	}}
}

// narrow is a port of an old one: ifTable alone.
func narrow(index int, descr string, bps, in, out float64) Row {
	return Row{Index: index, Cells: map[string]Cell{
		ifDescr: {Text: descr}, ifAdminStatus: n(1), ifOperStatus: n(1), ifSpeed: n(bps),
		narrowIn.octets: n(in), narrowIn.packets[0]: n(0), ifInErrors: n(0), narrowOut.octets: n(out),
	}}
}

var start = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func near(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 1e-6 }

// In and out are apart, each its share of the speed, and the errors are a share
// of the packets, those in error among them.
func TestWhatGoesThroughAPort(t *testing.T) {
	a := Read([]Row{wide(3, "Gi0/3", 1000, 1e12, 5e12, 1000, 10)}, start, nil)
	if r := Between(nil, a); len(r) != 1 || r[0].In != (Flow{}) || r[0].Out != (Flow{}) || r[0].Name != "Gi0/3" || r[0].Alias != "to Gi0/3" {
		t.Fatalf("a first reading: %+v", r)
	}
	b := Read([]Row{wide(3, "Gi0/3", 1000, 1e12+1.25e9, 5e12+1.25e8, 1990, 20)}, start.Add(10*time.Second), a)
	r := Between(a, b)[0]
	if !near(r.In.Bits, 1e9) || !near(r.In.Use, 100) || !near(r.Out.Bits, 1e8) || !near(r.Out.Use, 10) {
		t.Errorf("in %+v, out %+v", r.In, r.Out)
	}
	if !near(r.In.Errors, 1) || !near(r.Out.Errors, 0) {
		t.Errorf("errors: in %v, out %v", r.In.Errors, r.Out.Errors)
	}
	if r.Alias != "to Gi0/3" || !r.Wide || r.Speed != 1e9 || !r.HighSpeed {
		t.Errorf("the port: %+v", r.Port)
	}
}

// A speed nobody gives is no share of a speed, and never 0 %: ifSpeed at its
// highest says the speed is elsewhere.
func TestAnUnknownSpeedHasNoShare(t *testing.T) {
	for _, bps := range []float64{0, noSpeed} {
		a := Read([]Row{narrow(1, "tun0", bps, 0, 0)}, start, nil)
		b := Read([]Row{narrow(1, "tun0", bps, 1000, 0)}, start.Add(time.Second), a)
		if r := Between(a, b)[0]; !near(r.In.Bits, 8000) || r.In.Use != nil || r.UseFormula(false) != "" {
			t.Errorf("ifSpeed %v: %+v, %q", bps, r.In, r.UseFormula(false))
		}
	}
}

// A device with 32-bit counters alone is read with them: once round is put
// right, and a time in which they could have gone round twice says nothing.
func TestCountersOfThirtyTwoBits(t *testing.T) {
	a := Read([]Row{narrow(1, "eth0", 1e9, 1<<32-1000, 0)}, start, nil)
	b := Read([]Row{narrow(1, "eth0", 1e9, 249000, 0)}, start.Add(10*time.Second), a)
	if r := Between(a, b)[0]; r.TooFast || !near(r.In.Bits, 200000) || r.Name != "eth0" || r.Wide {
		t.Errorf("round once: %+v, %+v", r.Port, r.In)
	}
	late := Read([]Row{narrow(1, "eth0", 1e9, 249000, 0)}, start.Add(40*time.Second), a)
	if r := Between(a, late)[0]; !r.TooFast || r.In.Bits != nil {
		t.Errorf("40 s at 1 Gbit/s: %+v", r)
	}
	p := a.Ports[0]
	if !p.Follows(10*time.Second) || p.Follows(time.Minute) || !(Port{Wide: true, Speed: 1e11}).Follows(time.Hour) {
		t.Error("a 32-bit counter is followed at 1 Gbit/s every 10 s and not every minute")
	}
}

// A device that restarted begins its counters again, and may give a port's
// number to another: neither is a rate, and the names are read again.
func TestARestartIsNoFigure(t *testing.T) {
	a := Read([]Row{wide(1, "Gi0/1", 1000, 1e12, 1e12, 5, 0), wide(2, "Gi0/2", 1000, 1e12, 1e12, 5, 0)}, start, nil)
	if got := Columns(a); slices.Contains(got, ifAlias) || slices.Contains(got, narrowIn.octets) || !slices.Contains(got, wideIn.octets) {
		t.Errorf("the second reading asks for %v", got)
	}
	light := func(r Row) Row { delete(r.Cells, ifAlias); return r }
	b := Read([]Row{light(wide(1, "Gi0/1", 1000, 500, 500, 1, 0)), light(wide(2, "Vlan2", 1000, 2e12, 2e12, 9, 0))}, start.Add(10*time.Second), a)
	for _, r := range Between(a, b) {
		if r.In.Bits != nil || r.Out.Bits != nil {
			t.Errorf("%s: %+v", r.Name, r)
		}
	}
	if !slices.Contains(Columns(b), ifAlias) {
		t.Error("the names are not read again after a port changed its number")
	}
	c := Read([]Row{wide(1, "Gi0/1", 1000, 1250, 500, 1, 0), wide(2, "Vlan2", 1000, 2e12, 2e12, 9, 0)}, start.Add(20*time.Second), b)
	if r := Between(b, c); !near(r[0].In.Bits, 600) || r[1].Alias != "to Vlan2" || slices.Contains(Columns(c), ifAlias) {
		t.Errorf("the round after: %+v", r)
	}
}

// What a session goes on computing is what the view shows.
func TestTheFormulasSayWhatTheViewShows(t *testing.T) {
	rows := func(k float64) []Row {
		return []Row{wide(3, "Gi0/3", 1000, 1e12+k*1.25e8, 5e12+k*2.5e8, 1000+k*90, k*10), narrow(4, "eth4", 1e8, k*1.25e6, k*2.5e6)}
	}
	a := Read(rows(0), start, nil)
	b := Read(rows(1), start.Add(10*time.Second), a)
	read := func(oid string) (calc.Reading, bool) {
		cut := strings.LastIndexByte(oid, '.')
		for i := range b.Ports {
			if oid[cut+1:] != string(rune('0'+b.Ports[i].Index)) {
				continue
			}
			was, _ := rows(0)[i].num(oid[:cut])
			now, ok := rows(1)[i].num(oid[:cut])
			d := now - was
			rate := d / 10
			return calc.Reading{Value: &now, Delta: &d, Rate: &rate}, ok
		}
		return calc.Reading{}, false
	}
	value := func(src string) *float64 {
		f, err := calc.Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		v, ok, err := f.Eval(read)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", src, ok, err)
		}
		return &v
	}
	for _, r := range Between(a, b) {
		for _, out := range []bool{false, true} {
			f := r.In
			if out {
				f = r.Out
			}
			if v := value(r.UseFormula(out)); f.Use == nil || !near(v, *f.Use) {
				t.Errorf("%s out %v: the session says %v %%, the view %v", r.Name, out, *v, f.Use)
			}
			if v := value(r.BitsFormula(out)); f.Bits == nil || !near(v, *f.Bits) {
				t.Errorf("%s out %v: the session says %v bit/s, the view %v", r.Name, out, *v, f.Bits)
			}
			src := r.ErrorsFormula(out)
			if (src == "") != (f.Errors == nil) {
				t.Errorf("%s out %v: %q for %v", r.Name, out, src, f.Errors)
			} else if src != "" && !near(value(src), *f.Errors) {
				t.Errorf("%s out %v: the session says %v %% of errors, the view %v", r.Name, out, *value(src), *f.Errors)
			}
		}
	}
}

// Packets thrown away for want of room are a figure of their own, per second,
// and the formula of a session says the same.
func TestThePacketsAPortThrowsAway(t *testing.T) {
	row := func(in, out float64) Row {
		r := wide(3, "Gi0/3", 1000, 1e9, 1e9, 100, 0)
		r.Cells[ifInDiscards], r.Cells[ifOutDiscards] = n(in), n(out)
		return r
	}
	a := Read([]Row{row(5, 100)}, start, nil)
	b := Read([]Row{row(5, 600)}, start.Add(10*time.Second), a)
	r := Between(a, b)[0]
	if !near(r.In.Dropped, 0) || !near(r.Out.Dropped, 50) {
		t.Errorf("dropped in %v, out %v", r.In.Dropped, r.Out.Dropped)
	}
	if f := r.DroppedFormula(true); f != "rate("+ifOutDiscards+".3)" {
		t.Errorf("formula %q", f)
	} else if _, err := calc.Parse(f); err != nil {
		t.Error(err)
	}
	if f := Read([]Row{wide(3, "Gi0/3", 1000, 1, 1, 1, 0)}, start, nil).Ports[0].DroppedFormula(false); f != "" {
		t.Errorf("a port that does not count them: %q", f)
	}
	for _, c := range [][]string{Columns(nil), OctetColumns(nil)} {
		if !slices.Contains(c, ifInDiscards) != !slices.Contains(c, ifOutDiscards) {
			t.Errorf("one way alone is read: %v", c)
		}
	}
}
