package native

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/routes"
)

func way(dest, hop, port string) routes.Route {
	r := routes.Route{Key: dest + hop, Dest: netip.MustParsePrefix(dest), Port: port, Kind: routes.Direct, Proto: routes.ProtoLocal, Metric: -1, Age: -1, Active: true}
	if hop != "" {
		r.NextHop, r.Kind, r.Proto = netip.MustParseAddr(hop), routes.Via, 13
	}
	return r
}

func openPaths(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openNetworks(t)
	s.app.ways = map[string][]routes.Route{
		"10.0.0.5": {way("10.0.0.0/24", "", "Vl1"), way("0.0.0.0/0", "10.0.0.1", "")},
		"10.0.0.1": {way("10.0.0.0/24", "", "Vl1"), way("10.0.7.0/24", "", "Vl7"), way("10.9.0.0/16", "10.0.0.5", "Vl1"), way("172.16.0.0/12", "203.0.113.9", "Gi1/0/24")},
	}
	return s, p
}

func (s *shell) path(p *topoPage, from, to string) {
	s.t.Helper()
	p.trace.from.set("", from)
	p.trace.to.set("", to)
	s.frame()
	s.push(&p.trace.run)
	s.settle("the path to "+to, func() bool { return p.trace.stop == nil })
	s.frame()
}

// The path from one device to another is chosen on the map, asked of each
// device on the way and drawn over the links, the switches between included.
func TestAPathIsShownOnTheMap(t *testing.T) {
	s, p := openPaths(t)
	p.selected = accessNode
	s.frame()
	s.push(&p.trace.fromHere)
	if !p.trace.open || p.trace.from.text() != "access-01" || p.trace.path != nil {
		t.Fatalf("from %q, path %v", p.trace.from.text(), p.trace.path)
	}
	p.selected = phoneNode
	s.frame()
	s.push(&p.trace.toHere)
	s.settle("the path", func() bool { return p.trace.stop == nil && p.trace.path != nil })
	s.frame()

	var asked []string
	for _, c := range s.app.netCalls() {
		if strings.HasPrefix(c, "route ") {
			asked = append(asked, c)
		}
	}
	// The next hop of the first is looked for in its table too.
	if !slices.Equal(asked, []string{"route 10.0.0.5 10.0.7.20", "route 10.0.0.5 10.0.0.1", "route 10.0.0.1 10.0.7.20"}) {
		t.Errorf("asked %q", asked)
	}
	// Up to the core, which routes, and back down through the switch.
	want := []traceLeg{{accessNode, coreNode, true}, {coreNode, accessNode, true}, {accessNode, phoneNode, true}}
	if !slices.Equal(p.trace.legs, want) || len(p.trace.on) != 3 || p.trace.ends[phoneNode] != routes.Arrives {
		t.Errorf("drawn %+v, on %v, ends %v", p.trace.legs, p.trace.on, p.trace.ends)
	}
	s.wants("From access-01 to phone & co (10.0.7.20)", "Reaches phone & co.", "default → 10.0.0.1 · Vl1 · OSPF", "10.0.7.0/24 · Vl7", "through access-01")

	// What it says is about the path until a device is chosen, and again after.
	p.selected = coreNode
	s.frame()
	if strings.Contains(s.drawn(), "Reaches phone") {
		t.Error("the path is told over the device chosen")
	}
	p.selected = ""
	s.frame()
	s.wants("Reaches phone & co.")

	// The way back is its own question, when the other end can be asked.
	if p.canGoBack() {
		t.Error("a device nobody asks is offered to say the way back")
	}
	s.path(p, "access-01", "core-sw-01")
	s.push(&p.trace.back)
	s.settle("the way back", func() bool { return p.trace.stop == nil })
	s.frame()
	s.wants("From core to access-01", "Reaches access-01.", "10.0.0.0/24 · Vl1")

	// Another map, and none.
	s.push(&p.trace.clear)
	if p.trace.path != nil || p.trace.on != nil || p.trace.from.text() != "" {
		t.Error("the path is still there")
	}
}

func TestAPathSaysWhereItIsLost(t *testing.T) {
	s, p := openPaths(t)
	s.fromPanel(p, panelStudy, &p.trace.toggle)
	for _, c := range []struct{ to, on, says string }{
		{"192.0.2.7", coreNode, "core has no route to it"},
		{"10.9.0.4", coreNode, "core sends it back to access-01"},
		{"172.16.3.3", coreNode, "core hands it to 203.0.113.9, which is no device of the map"},
		{"10.0.7.99", coreNode, "core is on this address’s network"},
	} {
		s.path(p, "access-01", c.to)
		if len(p.trace.ends) != 1 || p.trace.ends[c.on] == routes.Goes {
			if c.to != "10.9.0.4" {
				t.Errorf("%s ends at %v", c.to, p.trace.ends)
			}
		}
		if !strings.Contains(s.drawn(), c.says) {
			t.Errorf("%s: not said: %s, but %q", c.to, c.says, s.drawn())
		}
	}
	// What cannot be asked for is said where it is written.
	for _, c := range []struct{ from, to, says string }{
		{"nobody", "10.0.7.20", "No device of the map is called “nobody”"},
		{"access-01", "nowhere", "No device of the map is called “nowhere”"},
	} {
		s.path(p, c.from, c.to)
		if p.trace.path != nil || !strings.Contains(p.trace.wrong, c.says) {
			t.Errorf("from %s to %s: %q", c.from, c.to, p.trace.wrong)
		}
	}
	// Found by a part of its name, and by its address, one that names a port.
	s.path(p, "access", "core")
	if p.trace.path == nil || p.trace.path.To.String() != "10.0.0.1" {
		t.Errorf("%q %+v", p.trace.wrong, p.trace.path)
	}
}

// Nothing of the devices is shown in Anonymous Mode, in the fields either.
func TestAPathIsMasked(t *testing.T) {
	s, p := openPaths(t)
	p.selected = accessNode
	s.frame()
	s.push(&p.trace.fromHere)
	p.selected = coreNode
	s.frame()
	s.push(&p.trace.toHere)
	s.settle("the path", func() bool { return p.trace.stop == nil && p.trace.path != nil })
	s.u.anon.on = true
	s.frame()
	s.frame()
	got := s.drawn() + p.trace.from.text() + p.trace.to.text()
	for _, real := range []string{"access-01", "core", "10.0.0."} {
		if strings.Contains(got, real) {
			t.Errorf("%q is shown", real)
		}
	}
}

// An address used at two sites is, for each device, the one nearest to it.
func TestTheNearestOfTwoIsMeant(t *testing.T) {
	links := map[string][]string{"a": {"b"}, "b": {"a", "c"}, "c": {"b", "d"}, "d": {"c"}}
	if got := routes.Nearest(links, "a", []string{"d", "b"}); !slices.Equal(got, []string{"b"}) {
		t.Error(got)
	}
	if got := routes.Nearest(links, "a", []string{"x", "y"}); len(got) != 2 {
		t.Error(got)
	}
	if got := wayBetween(links, "a", "d"); !slices.Equal(got, []string{"a", "b", "c", "d"}) {
		t.Error(got)
	}
	if got := wayBetween(links, "a", "x"); got != nil {
		t.Error(got)
	}
}
