package simulator

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// pilotedModel is a shipped model as pilotedAt has pilotModel.
func pilotedModel(t *testing.T, model string, t0 time.Time, change func(*Device)) *piloted {
	t.Helper()
	d := Device{ID: "pilot-1", Name: "pilot", Model: model, Address: "127.0.0.1", Versions: []string{"v2c"}, Community: "public"}
	if change != nil {
		change(&d)
	}
	objs, _, l, err := d.made()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := newTree(objs)
	if err != nil {
		t.Fatal(err)
	}
	l.rand = rand.New(rand.NewPCG(1, 1)) // the same draws each time
	l.beginAt(t0, 1)
	return &piloted{t, l, tr, objs, t0, t0}
}

func (p *piloted) reads(o string) any {
	p.t.Helper()
	return readAt(p.tr, o, clock{started: p.t0, now: p.now, live: p.l.state.Load().view(p.now)})
}

// The server heats up with what it is asked and with its air, its fans go after, and
// air that is too hot for too long has a power supply stop.
func TestTheServerLivesAsOne(t *testing.T) {
	p := pilotedModel(t, "hpe-ilo5", noon, nil)
	p.near("cpu1", 45, 1.5)
	p.near("load", 240, 15)
	p.near("rebuild", 100, 0)
	p.set("cpuLoad", 100)
	p.goes(time.Hour)
	if x := p.is("cpu1"); x < 62 || x >= 70 {
		t.Errorf("working all it can in a cool room, the processor is at %.1f", x)
	}
	p.set("cpuLoad", 60)
	p.goes(time.Hour)
	cool, slow := p.is("cpu1"), p.is("fanSpeed")

	// A fan stops: the processor behind it heats up more than the other.
	if err := p.l.start("fan-stopped", 2, p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(20 * time.Minute)
	one, two := p.is("cpu1"), p.is("cpu2")
	if one < cool+8 || two > one-5 || p.is("fanSpeed") < slow+15 {
		t.Errorf("with fan 2 stopped: %.1f and %.1f from %.1f, the fans at %.0f %% from %.0f %%", one, two, cool, p.is("fanSpeed"), slow)
	}
	_ = p.l.stop("fan-stopped", 2, p.now)
	p.goes(time.Hour)
	p.near("cpu1", cool, 0.5)

	// The air conditioning stops.
	if err := p.l.start("air-conditioning-stops", 1, p.now); err != nil {
		t.Fatal(err)
	}
	p.goes(30 * time.Minute)
	p.near("psu.2", 1, 0)
	if x := p.is("cpu1"); x < cool+8 {
		t.Errorf("the air is at %.0f, and the processor at %.1f from %.1f", p.is("inlet"), x, cool)
	}
	p.goes(10 * time.Minute)
	p.near("psu.2", 2, 0)
	p.near("psu.1", 1, 0)
	c := p.said(ChangeBreakdown, "A power supply overheats")
	if c == nil || c.Why == nil || c.Why.Name != "Air intake" || c.Why.Limit != 38 {
		t.Errorf("why the power supply stopped is not said: %+v", c)
	}
	_ = p.l.stop("air-conditioning-stops", 1, p.now)
	p.goes(90 * time.Minute)
	p.near("psu.2", 1, 0)
	p.near("inlet", 21, 0.01)

	// A disk that is replaced has the volume rebuilt.
	const volume = "1.3.6.1.4.1.232.3.2.3.1.1.4.0.1"
	_ = p.l.start("disk-failed", 3, p.now)
	p.goes(time.Minute)
	p.near("rebuild", 0, 0)
	if v := p.reads(volume); v != 5 {
		t.Errorf("without its disk the volume is in state %v", v)
	}
	_ = p.l.stop("disk-failed", 3, p.now)
	p.goes(20 * time.Minute)
	p.near("rebuild", 50, 1)
	if v := p.reads(volume); v != 7 {
		t.Errorf("being rebuilt the volume is in state %v", v)
	}
	p.goes(21 * time.Minute)
	if v := p.reads(volume); v != 2 {
		t.Errorf("rebuilt, the volume is in state %v", v)
	}
}

// Switched on with the autopilot it starts cold with its fans at full speed, and a
// week goes by without an alert nobody asked for.
func TestTheServerHasAQuietWeek(t *testing.T) {
	p := pilotedModel(t, "hpe-ilo5", noon, func(d *Device) { d.Pilot = Pilot{On: true} })
	p.near("fanSpeed", 100, 1)
	p.near("load", 90, 1)
	if x := p.is("cpu1"); x > 26 {
		t.Errorf("just switched on, the processor is at %.1f", x)
	}
	p.goes(20 * time.Minute)
	if x := p.is("fanSpeed"); x > 75 {
		t.Errorf("the fans still turn at %.0f %%", x)
	}
	_ = p.l.setPilot(Pilot{On: true, Speed: 600}, p.now)
	low, high := math.Inf(1), 0.0
	for range days(7, 2) * 24 * 6 {
		p.goes(time.Second) // ten minutes of its own
		x := p.is("cpu1")
		low, high = min(low, x), max(high, x)
		if v := p.reads("1.3.6.1.4.1.232.2.1.3.0"); v != 2 {
			t.Fatalf("after %v it says that it is in state %v, the processor at %.1f, the air at %.1f, the activity at %.0f", p.l.state.Load().ownAt(p.now).Sub(p.t0), v, x, p.is("inlet"), p.is("cpuLoad"))
		}
	}
	if low > 45 || high < 58 {
		t.Errorf("in a week the processor went from %.1f to %.1f", low, high)
	}
}
