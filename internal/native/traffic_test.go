package native

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/traffic"
)

// port is a row of a device's interface tables: a 1 Gbit/s port with 64-bit
// counters, and the octets it received.
func portRead(index int, name string, up bool, in float64) traffic.Row {
	n := func(v float64) traffic.Cell { return traffic.Cell{Num: &v} }
	oper := 2.0
	if up {
		oper = 1
	}
	const e, x = "1.3.6.1.2.1.2.2.1.", "1.3.6.1.2.1.31.1.1.1."
	return traffic.Row{Index: index, Cells: map[string]traffic.Cell{
		x + "1": {Text: name}, x + "18": {Text: "to 10.9.9.9"}, e + "7": n(1), e + "8": n(oper), x + "15": n(1000),
		x + "6": n(in), x + "7": n(100), e + "14": n(0), x + "10": n(0),
	}}
}

func openTraffic(t *testing.T, at *time.Time, in ...float64) *shell {
	t.Helper()
	s := openNetwork(t, netTraffic)
	n := 0
	s.app.traffic = func(device string, before *traffic.Reading) (*traffic.Reading, error) {
		if device != "10.0.0.1" {
			return nil, errors.New(device + ": request timeout")
		}
		v := in[min(n, len(in)-1)]
		n++
		return traffic.Read([]traffic.Row{portRead(1, "Gi0/1", true, v), portRead(2, "Gi0/2", false, 0)}, *at, before), nil
	}
	return s
}

// The ports are read while the view is drawn: the first reading has no rate,
// the second comes soon after it with them, a port that is down is not shown
// until it is asked for, and nothing is asked once another view is.
func TestTheTrafficIsReadWhileItIsShown(t *testing.T) {
	at := time.Now()
	s := openTraffic(t, &at, 0, 1.25e9*0.95)
	p := &s.u.network.traffic
	s.push(&p.run)
	s.settle("a first reading", func() bool { return p.now != nil })
	if len(p.shown) != 1 || p.shown[0].In.Bits != nil || !strings.Contains(s.drawn(), "The rates come with the second reading.") {
		t.Fatalf("the first reading: %+v", p.shown)
	}
	if wait := time.Until(p.next); wait > firstRates {
		t.Errorf("the second is due in %v", wait)
	}
	at, p.next = at.Add(10*time.Second), time.Now()
	s.settle("the second", func() bool { return p.shown[0].In.Bits != nil })
	drawn := s.drawn()
	for _, want := range []string{"Gi0/1", "950.0 Mbit/s", "95.0 %", "1.0 Gbit/s", "0 bit/s"} {
		if !strings.Contains(drawn, want) {
			t.Errorf("%q is not drawn in %s", want, drawn)
		}
	}
	if strings.Contains(drawn, "Gi0/2") {
		t.Error("a port that is down is shown")
	}
	if wait := time.Until(p.next); wait < 5*time.Second || wait > 10*time.Second {
		t.Errorf("the next is due in %v", wait)
	}

	// Left for another view, nothing is read; come back to long after, the
	// rate is not the average of the time away.
	asked := len(s.app.netCalls())
	s.u.network.view.Selected = netTools
	p.next = time.Now()
	s.frame()
	s.frame()
	if got := len(s.app.netCalls()); got != asked {
		t.Errorf("%d readings with the view away", got-asked)
	}
	at = at.Add(time.Hour)
	s.u.network.view.Selected = netTraffic
	s.settle("the one after", func() bool { return p.now.At.Equal(at) })
	if p.shown[0].In.Bits != nil {
		t.Errorf("a rate over an hour: %v", *p.shown[0].In.Bits)
	}

	// Another device chosen is read instead, and one that does not answer says
	// why.
	p.device.Selected = 1
	s.settle("the other device", func() bool { return p.failed != "" })
	if p.of != "10.0.0.5" || p.now != nil || !strings.Contains(s.drawn(), "request timeout") {
		t.Errorf("%s: %q", p.of, p.failed)
	}
	s.push(&p.run)
	if p.on {
		t.Error("Stop did not stop it")
	}
}

// The ports ticked become a session: each its share of its speed both ways and
// its errors, a band on each, at the period chosen.
func TestThePortsTickedAreWatched(t *testing.T) {
	at := time.Now()
	s := openTraffic(t, &at, 0)
	p := &s.u.network.traffic
	s.push(&p.run)
	s.settle("a reading", func() bool { return p.now != nil })
	s.push(&p.keep)
	if p.watch != nil {
		t.Fatal("asked with no port ticked")
	}
	s.push(clickOf(p.ticks, "1|Gi0/1"))
	if !p.ticked["1|Gi0/1"] {
		t.Fatal("not ticked")
	}
	s.push(&p.keep)
	d := p.watch
	if d == nil || len(d.ports) != 1 {
		t.Fatalf("%+v", d)
	}
	if !strings.Contains(s.drawn(), "5 objects read each time.") {
		t.Errorf("the cost is not said: %s", s.drawn())
	}
	s.press(key.NameEscape, 0)
	if p.watch != nil || !p.on {
		t.Fatal("Escape closes the dialog and nothing else")
	}
	s.push(&p.keep)
	d = p.watch
	d.use.SetText("80")
	d.every.Selected = 1
	s.push(&d.save)
	s.settle("watched", func() bool { return slices.Contains(s.said, "1 port of core watched: see the Monitor tab.") })
	f := s.app.forms[0]
	if f.Name != "Traffic of core" || !slices.Equal(f.Targets, []string{"10.0.0.1"}) || f.IntervalMs != 30000 || len(f.OIDs) != 0 {
		t.Errorf("%+v", f)
	}
	var names []string
	for _, v := range f.Calcs {
		names = append(names, v.Name+" "+v.Unit)
		limit := 80.0
		if strings.Contains(v.Name, "errors") {
			limit = 1
		}
		if b := f.Thresholds[v.Key]; b == nil || *b.Max != limit || b.ForSeconds != 300 || !b.AlertEnabled {
			t.Errorf("%s: band %+v", v.Name, b)
		}
		if _, err := calc.Parse(v.Formula); err != nil {
			t.Error(err)
		}
	}
	if !slices.Equal(names, []string{"Gi0/1 in %", "Gi0/1 out %", "Gi0/1 errors in %"}) {
		t.Errorf("it computes %v", names)
	}
	if len(p.ticked) != 0 {
		t.Error("the ports watched are still ticked")
	}
}

// A 32-bit counter goes round in 34 s at 1 Gbit/s: a period that would miss it
// is not offered to start with.
func TestAPeriodTooLongForTheCountersIsRefused(t *testing.T) {
	d := &watchDialog{ports: []traffic.Port{{Name: "eth0", Speed: 1e9}, {Name: "eth1", Speed: 1e9, Wide: true}}}
	d.every.Selected = 2
	if port, longest := d.cannotFollow(); port == nil || port.Name != "eth0" || longest != 10*time.Second {
		t.Errorf("every minute: %+v, %v", port, longest)
	}
	d.every.Selected = 0
	if port, _ := d.cannotFollow(); port != nil {
		t.Errorf("every 10 s: %+v", port)
	}
	d.ports[0].Speed = 1e10
	if port, longest := d.cannotFollow(); port == nil || longest != 0 {
		t.Errorf("at 10 Gbit/s: %+v, %v", port, longest)
	}
}

// The CSV holds the ports shown, the figures in full, and an unknown one empty.
func TestTheTrafficIsExported(t *testing.T) {
	at := time.Now()
	s := openTraffic(t, &at, 0, 1.25e8)
	path := filepath.Join(t.TempDir(), "traffic.csv")
	s.u.files = &fakeDialogs{path: path}
	p := &s.u.network.traffic
	s.push(&p.run)
	s.settle("a reading", func() bool { return p.now != nil })
	at, p.next = at.Add(10*time.Second), time.Now()
	s.settle("the second", func() bool { return p.shown[0].In.Bits != nil })
	s.push(&p.csv)
	s.settle("saved", func() bool { return len(s.said) > 0 })
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(body), "\n")
	if len(lines) != 2 || lines[1] != "Gi0/1,1,to 10.9.9.9,up,1000000000,100000000,10,0,0,0," {
		t.Errorf("%q", lines)
	}
}
