package native

import (
	"strings"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/topology"
)

// readAs has the maps have read a network: each device with what it is plugged into, "port
// name port" each.
func (p *topoPage) readAs(of map[string][]string) {
	p.seen = map[string]*app.MapSeen{}
	for what, heard := range of {
		f := strings.Fields(what) // address, name, kind
		s := &app.MapSeen{Sighting: topology.Sighting{Address: f[0], Name: f[1], Kind: f[2]}}
		for _, h := range heard {
			q := strings.Fields(h)
			s.Neighbours = append(s.Neighbours, topology.Heard{On: q[0], Neighbour: portmap.Neighbour{Name: q[1], Port: q[2], Protocol: "lldp"}})
		}
		p.seen[f[0]] = s
	}
	p.remembered, p.stale = nil, true
}

// builtLyon is the plan of Lyon as it was put in place: the firewall in another port than was
// drawn, the core through a switch nobody drew, and no access point yet.
func builtLyon() map[string][]string {
	return map[string][]string{
		"10.20.0.1 fw-lyon-01 router":  {"port3 sw-lyon-01 Gi1/0/48"},
		"10.20.0.11 sw-lyon-01 switch": {"Gi1/0/48 fw-lyon-01 port3", "Te1/1/1 sw-attic 25"},
		"10.20.0.12 sw-attic switch":   {"25 sw-lyon-01 Te1/1/1", "26 core-sw-01 Te1/0/1"},
		"10.0.0.1 core-sw-01 switch":   {"Te1/0/1 sw-attic 26"},
	}
}

func TestAPlanIsPutBesideTheNetwork(t *testing.T) {
	s, p := openAPlan(t)
	p.seen, p.remembered, p.stale = nil, nil, true
	s.frame()
	s.push(&p.plan.beside.open)
	s.frame()
	if p.plan.beside.on {
		t.Fatal("a plan is compared with nothing")
	}
	p.readAs(builtLyon())
	s.frame()
	s.push(&p.plan.beside.open)
	for range 3 {
		s.frame()
	}
	b := p.beside()
	if b == nil || p.board != boardBeside {
		t.Fatal("the plan is not compared")
	}
	for id, want := range map[string]mapState{"fw": mapAnswers, "sw": mapAnswers, "core": mapAnswers, "ap": mapPlanned} {
		if got := p.stateOf(p.byID[id]); got != want {
			t.Errorf("%s is drawn %d, want %d", id, got, want)
		}
	}
	s.draws("Compared with the network", "In port3 — Gi1/0/48, and not port2 — Gi1/0/48", "It goes through sw-attic, which is not on the plan", "Not in place yet",
		"Not found in what your maps read", "Of one cable, nobody can tell", "3 in place", "0 of 3 cables as drawn")

	// A line goes to what it is about, which says how it was found once it is chosen.
	s.push(b.rows["c:one"])
	s.frame()
	if p.marks.gone.link != cableKey("one") {
		t.Fatalf("the line pressed goes to %+v", p.marks.gone)
	}
	p.choose(chosen{link: cableKey("one")})
	s.frame()
	s.draws("In port3 — Gi1/0/48, and not port2 — Gi1/0/48")
	s.push(&b.take)
	s.frame()
	if c := p.shown().Plan.cable("one"); c.APort != "port3" || c.BPort != "Gi1/0/48" || !c.There || b.cableOf("one").State != topology.CableAsDrawn || p.plan.form.aPort.Text() != "port3" {
		t.Errorf("the ports it is in: %+v, %+v, %q", c, b.cableOf("one"), p.plan.form.aPort.Text())
	}
	s.push(&p.plan.undo)
	p.choose(chosen{})

	// Once it is corrected, it can be said to be in place, and gone back on.
	p.readAs(map[string][]string{
		"10.20.0.1 fw-lyon-01 router":  {"port2 sw-lyon-01 Gi1/0/48"},
		"10.20.0.11 sw-lyon-01 switch": {"Gi1/0/48 fw-lyon-01 port2", "Te1/1/1 core-sw-01 Te1/0/1"},
		"10.0.0.1 core-sw-01 switch":   {"Te1/0/1 sw-lyon-01 Te1/1/1"},
	})
	s.frame()
	s.frame()
	s.push(&b.mark)
	s.frame()
	plan := p.shown().Plan
	if one, two, three := plan.cable("one"), plan.cable("two"), plan.cable("three"); !one.There || !two.There || one.APort != "port2" || two.APort != "Te1/1/1" || two.BPort != "Te1/0/1" || three.APort != "" {
		t.Errorf("marked: %+v %+v %+v", one, two, three)
	}
	s.push(&p.plan.undo)
	s.frame()
	if c := p.shown().Plan.cable("two"); c.There || c.APort != "" {
		t.Errorf("gone back on: %+v", c)
	}

	// Nobody who may not draw marks anything, and the comparison ends with the plan.
	p.showMap(p.doc.Maps[0])
	s.frame()
	if p.beside() != nil || p.plan.beside.on {
		t.Error("a map is compared with itself")
	}
}

// What answers no longer, and what is not what was drawn, are told apart from what is there.
func TestWhatIsNotAsItWasDrawnIsToBeChecked(t *testing.T) {
	s, p := openAPlan(t)
	p.readAs(map[string][]string{"10.20.0.1 gw router": nil, "10.20.0.11 sw-lyon-01 host": nil, "10.0.0.1 core-sw-01 switch": nil, "10.20.0.77 ap-lyon-01 ap": nil})
	p.answers = map[string]string{"10.0.0.1": "timeout"}
	p.showBeside(true)
	s.frame()
	s.frame()
	for id, want := range map[string]mapState{"fw": mapAlerted, "sw": mapAlerted, "core": mapSilent, "ap": mapAnswers} {
		if got := p.stateOf(p.byID[id]); got != want {
			t.Errorf("%s is drawn %d, want %d", id, got, want)
		}
	}
	s.draws("It calls itself gw", "It no longer answers", "3 to check", "1 in place")
}
