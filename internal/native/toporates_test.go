package native

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"

	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
)

// counting has the ports asked carry so many bits per second, each way, at a
// gigabit: what each says is given by the device and the port. A negative figure
// is a port that counts nothing.
func counting(says func(device string, index int) (in, out float64)) func(map[string][]int, map[string]*traffic.Reading) map[string]*traffic.Reading {
	began := time.Now().Add(-time.Hour)
	return func(ports map[string][]int, before map[string]*traffic.Reading) map[string]*traffic.Reading {
		out := map[string]*traffic.Reading{}
		for device, on := range ports {
			at := time.Now()
			if was := before[device]; was != nil {
				at = was.At.Add(10 * time.Second)
			}
			var rows []traffic.Row
			for _, i := range on {
				num := func(v float64) traffic.Cell { return traffic.Cell{Num: &v} }
				r := traffic.Row{Index: i, Cells: map[string]traffic.Cell{
					"1.3.6.1.2.1.31.1.1.1.1": {Text: "p" + strconv.Itoa(i)}, "1.3.6.1.2.1.31.1.1.1.15": num(1000)}}
				if a, b := says(device, i); a >= 0 {
					r.Cells["1.3.6.1.2.1.31.1.1.1.6"] = num(a / 8 * at.Sub(began).Seconds())
					r.Cells["1.3.6.1.2.1.31.1.1.1.10"] = num(b / 8 * at.Sub(began).Seconds())
				}
				rows = append(rows, r)
			}
			out[device] = traffic.Read(rows, at, before[device])
		}
		return out
	}
}

// The ports at the ends of the links are read, each link by one of them, and
// what goes through is shown: on the links, in their details, and written where
// a link is more than half full. Nothing is read once it is not wanted.
func TestTheTrafficOfTheLinks(t *testing.T) {
	s, p := openLarge(t)
	const core, sw = "10.1.1.1", "10.1.1.10"
	uplink := slices.IndexFunc(p.graph.Links, func(l topology.Link) bool { return l.A == "d:"+core && l.B == "d:"+sw })
	across := slices.IndexFunc(p.graph.Links, func(l topology.Link) bool { return l.A == "d:"+core && l.B == "d:10.2.1.1" })
	if uplink < 0 || across < 0 {
		t.Fatal("no link between the core and its switch, or another core")
	}
	port, back := p.graph.Links[uplink].AIndex, p.graph.Links[uplink].BIndex
	if port == 0 || back == 0 {
		t.Fatalf("the ports of %+v are not known", p.graph.Links[uplink])
	}
	s.app.counted = counting(func(device string, index int) (float64, float64) {
		switch {
		case device == sw && index == back:
			return 900e6, 20e6 // from the core, and to it
		case device == core && index == p.graph.Links[across].AIndex:
			return 30e6, 850e6
		case device == "10.2.1.10":
			return -1, -1
		}
		return 2e6, 300
	})
	if p.ratesNow() != nil {
		t.Error("read before it was asked for")
	}
	s.fromPanel(p, panelLayers, &p.flow.toggle)
	s.settle("the first reading", func() bool { return p.flow.stop == nil && len(p.flow.readings) > 0 })
	s.panelWants(p, panelLayers, "Traffic: the first rates are coming")
	p.flow.next = time.Time{}
	s.settle("the rates", func() bool { return p.flow.stop == nil && p.ratesNow()[uplink].known })
	r := p.ratesNow()[uplink]
	there, home := r.bits()
	if math.Abs(there-900e6) > 1e3 || math.Abs(home-20e6) > 1e3 || math.Abs(r.use()-90) > 0.01 || r.speed != [2]float64{1e9, 1e9} {
		t.Errorf("from the core %v, to it %v, %v %%", there, home, r.use())
	}
	// Each link by one end, the switches being those with the most links.
	asked := 0
	ends, _ := p.portsOf()
	for i, e := range ends {
		if e.device != "" {
			asked++
		}
		if strings.HasSuffix(p.graph.Links[i].B, "eth0") || p.byID["d:"+e.device] != nil && p.byID["d:"+e.device].Kind != "switch" && e.device != "" &&
			!slices.Contains([]string{p.graph.Links[i].A, p.graph.Links[i].B}, "d:10.2.1.10") {
			t.Errorf("%s is asked for %+v", e.device, p.graph.Links[i])
		}
	}
	if asked != len(p.graph.Links) {
		t.Errorf("%d links asked of %d", asked, len(p.graph.Links))
	}
	// One that counts nothing is left for the other end of the link.
	for i, l := range p.graph.Links {
		if l.A == "d:10.2.1.10" || l.B == "d:10.2.1.10" {
			if ends[i].device == "10.2.1.10" {
				t.Errorf("%+v is still asked of the one that says nothing", l)
			}
		}
	}

	p.view = topoView{scale: 1}
	s.frame()
	s.frame()
	s.wants("2 links nearly full", "85 %")
	s.panelWants(p, panelLayers, "2 links nearly full", "read at")
	p.selected = "d:" + sw
	s.frame()
	s.wants("900.0 Mbit/s", "20.0 Mbit/s", "1.0 Gbit/s")
	p.selected = ""
	// Joined, the thread says it.
	s.fromPanel(p, panelLook, &p.join)
	s.frame()
	s.wants("85 %")
	key := p.threads[slices.IndexFunc(p.threads, func(t mapThread) bool { return slices.Contains(t.links, across) })].key()
	p.chooseThread(key)
	s.frame()
	s.wants("850.0 Mbit/s (85.0 %)", "30.0 Mbit/s")
	p.thread = ""

	// The lights run, each way on its side, and stand still when the map does.
	lights := topoLines{seen: f32.Pt(2000, 2000)}
	line := []f32.Point{{X: 100, Y: 100}, {X: 900, Y: 100}}
	p.doc.Still, p.flow.step = false, 0.05
	s.u.runRate(&lights, "a line", line, 3, 3, r, 1, 1)
	first := *p.flow.run["a line"]
	s.u.runRate(&lights, "a line", line, 3, 3, r, 1, 1)
	if second := *p.flow.run["a line"]; second == first || len(lights.order) != 1 {
		t.Errorf("%v then %v, in %d colours", first, second, len(lights.order))
	}
	above, below := false, false
	for _, runs := range lights.of {
		for _, q := range runs {
			above, below = above || q.a.Y < 100, below || q.a.Y > 100
		}
	}
	if !above || !below {
		t.Errorf("above the line %v, below it %v", above, below)
	}
	p.doc.Still = true

	if !s.kept().Maps[0].Traffic {
		t.Error("not kept")
	}
	s.fromPanel(p, panelLayers, &p.flow.toggle)
	count := len(s.app.netCalls())
	p.flow.next = time.Time{}
	s.frame()
	s.frame()
	if got := s.app.netCalls()[count:]; slices.ContainsFunc(got, func(a string) bool { return strings.HasPrefix(a, "ports of") }) || p.ratesNow() != nil {
		t.Errorf("no longer wanted, and asked %q", got)
	}
}

// A map kept from before the ports' numbers were has its links read again, once.
func TestAMapWithoutPortNumbersReadsItsLinks(t *testing.T) {
	s, p := openMap(t)
	s.app.counted = counting(func(string, int) (float64, float64) { return 1e6, 1e6 })
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && len(p.graph.Links) > 0 && !p.stale })
	count := len(s.app.netCalls())
	s.fromPanel(p, panelLayers, &p.flow.toggle)
	s.settle("the links", func() bool { return len(s.app.netCalls()) > count && p.reading == nil && !p.stale })
	for range 4 {
		s.frame()
	}
	links := 0
	for _, a := range s.app.netCalls()[count:] {
		if strings.HasSuffix(a, "links") {
			links++
		}
	}
	if links != 1 {
		t.Errorf("the links read %d times: %q", links, s.app.netCalls()[count:])
	}
	s.panelWants(p, panelLayers, "No device gives the traffic of a link.")
}

// A link is as wide as what is behind it, and narrows towards the end.
func TestLinksNarrowAsTheyBranch(t *testing.T) {
	g := topology.Graph{}
	for _, id := range []string{"core", "a", "b", "p1", "p2", "p3"} {
		g.Nodes = append(g.Nodes, topology.Node{ID: id})
	}
	g.Links = []topology.Link{{A: "core", B: "a"}, {A: "b", B: "core"}, {A: "a", B: "p1"}, {A: "p2", B: "a"}, {A: "b", B: "p3"}, {A: "a", B: "gone"}}
	ranks, _ := ranksOf(&g)
	// The core, or its first switch, is where it is all seen from.
	if ranks[2] != (linkRank{behind: 1, down: true}) || ranks[3] != (linkRank{behind: 1}) || ranks[4] != (linkRank{behind: 1, down: true}) || ranks[5] != (linkRank{}) {
		t.Errorf("the ends: %+v", ranks)
	}
	if ranks[0].behind < 3 && ranks[1].behind < 2 {
		t.Errorf("the trunk: %+v", ranks)
	}
	p := &topoPage{ranks: ranks}
	a, b := p.widthsOf(2)
	in, out := p.widthsOf(0)
	if a <= b || rankWidth(100) <= rankWidth(10) || rankWidth(1e6) > 6 || max(in, out) <= a {
		t.Errorf("from %v to %v, the trunk from %v to %v", a, b, in, out)
	}
}

// A network's outline has no corners, and still has its devices in it.
func TestAnOutlineIsRound(t *testing.T) {
	for _, places := range [][]topoPoint{
		{{0, 0}, {100, 0}, {100, 100}, {0, 100}, {50, 50}},
		{{0, 0}, {400, 0}},
		{{0, 0}, {300, 40}, {120, 220}},
		{{0, 0}, {900, 0}, {900, 40}, {0, 40}},
	} {
		sharp := outline(places)
		soft := softened(sharp)
		for _, q := range places {
			if !within(q, soft, 12.5) {
				t.Errorf("%v is out of %v", q, soft)
			}
		}
		for _, q := range soft {
			if !within(q, sharp, 12.5) {
				t.Errorf("%v is far from %v", q, sharp)
			}
		}
		turn := func(line []topoPoint) (most float64) {
			for i := range line {
				a, b, c := line[(i+len(line)-1)%len(line)], line[i], line[(i+1)%len(line)]
				by := math.Abs(math.Atan2(c.Y-b.Y, c.X-b.X) - math.Atan2(b.Y-a.Y, b.X-a.X))
				most = max(most, min(by, 2*math.Pi-by))
			}
			return most
		}
		if len(sharp) > 2 && turn(soft) >= turn(sharp) {
			t.Errorf("turns by %v, and by %v before", turn(soft), turn(sharp))
		}
	}
	p := &topoPage{}
	here := p.soften("n", outline([]topoPoint{{0, 0}, {100, 0}, {100, 100}}))
	kept := p.softs["n"].soft
	there := p.soften("n", outline([]topoPoint{{10, 20}, {110, 20}, {110, 120}}))
	if &kept[0] != &p.softs["n"].soft[0] || math.Abs(there[0].X-here[0].X-10) > 1e-9 || math.Abs(there[0].Y-here[0].Y-20) > 1e-9 {
		t.Error("moved, and worked out again")
	}
}
