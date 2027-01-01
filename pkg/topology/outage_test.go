package topology

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"slices"
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/vpn"
)

// wires are devices and the cables between them, each said by both of its ends.
type wires struct {
	seen []Sighting
	said []layers.Said
	at   map[string]int
}

func (w *wires) add(address, name, kind string, more ...string) {
	if w.at == nil {
		w.at = map[string]int{}
	}
	w.at[name] = len(w.seen)
	w.seen = append(w.seen, Sighting{Address: address, Name: name, Kind: kind, Addresses: more})
	w.said = append(w.said, layers.Said{})
}

func (w *wires) tie(a string, pa int, b string, pb int) {
	for range 2 {
		s := &w.seen[w.at[a]]
		s.Neighbours = append(s.Neighbours, Heard{On: fmt.Sprint("Gi", pa), Index: pa,
			Neighbour: portmap.Neighbour{Name: b, Port: fmt.Sprint("Gi", pb), Protocol: "lldp", Kind: w.seen[w.at[b]].Kind}})
		a, pa, b, pb = b, pb, a, pa
	}
}

// headAndBranch are a core, a floor switch with two access points, and a branch of its own.
func headAndBranch(joined bool) *wires {
	w := &wires{}
	w.add("10.1.0.1", "core", "switch")
	w.add("10.1.0.2", "floor", "switch")
	w.add("10.1.0.11", "ap1", "ap")
	w.add("10.1.0.12", "ap2", "ap")
	w.add("10.1.0.20", "server", "host")
	w.add("10.2.0.1", "branch", "router")
	w.add("10.2.0.2", "branch-sw", "switch")
	w.tie("core", 7, "floor", 49)
	w.tie("floor", 1, "ap1", 1)
	w.tie("floor", 2, "ap2", 1)
	w.tie("core", 20, "server", 1)
	w.tie("branch", 1, "branch-sw", 49)
	if joined {
		w.tie("core", 40, "branch", 2)
	}
	return w
}

// names are the devices of some nodes, for a reader.
func (r *Remembered) names(ids ...string) []string {
	out := []string{}
	for _, n := range r.Graph.Nodes {
		if slices.Contains(ids, n.ID) {
			out = append(out, n.Name)
		}
	}
	slices.Sort(out)
	return out
}

func (r *Remembered) cut(o Outage) []string { return r.names(slices.Concat(o.Cut...)...) }

func (r *Remembered) ports(o Outage) (out []string) {
	for _, p := range o.Ports {
		out = append(out, fmt.Sprint(r.names(p.Node)[0], " ", p.Index))
	}
	slices.Sort(out)
	return out
}

func same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func TestWhatStopsWithASwitch(t *testing.T) {
	w := headAndBranch(true)
	r := Remember(w.seen, w.said)
	o := r.Outage([]string{"10.1.0.2", "10.1.0.2"}, nil)
	same(t, "stopped", r.names(o.Stopped...), "floor")
	same(t, "cut off", r.cut(o), "ap1", "ap2")
	// The core will say that its port went down, that one and no other, and so will they
	// when they are back.
	same(t, "the ports", r.ports(o), "ap1 1", "ap2 1", "core 7")
	if o.Apart != 0 || len(o.Alone)+len(o.Unknown) != 0 {
		t.Errorf("%+v", o)
	}
}

// One that is put in maintenance because it has stopped, and all that hangs from it with
// it: their links are those they had.
func TestWhatHasAlreadyStopped(t *testing.T) {
	w := headAndBranch(true)
	for _, name := range []string{"floor", "ap1", "ap2"} {
		w.seen[w.at[name]].Silent = true
	}
	r := Remember(w.seen, w.said)
	same(t, "cut off", r.cut(r.Outage([]string{"10.1.0.2"}, nil)), "ap1", "ap2")
	if !w.seen[w.at["floor"]].Silent {
		t.Error("what was given is changed")
	}
}

// Nothing known joins the two sites: that the other depends on the core is not known, and
// it is not said that it does not. What their tunnel says does join them.
func TestSitesNothingKnownJoins(t *testing.T) {
	w := headAndBranch(false)
	r := Remember(w.seen, w.said)
	o := r.Outage([]string{"10.1.0.1"}, nil)
	same(t, "cut off", r.cut(o), "server")
	if o.Apart != 2 {
		t.Errorf("%d are apart", o.Apart)
	}
	line := func(local, remote string) *vpn.Summary {
		return &vpn.Summary{Family: "x", Lines: []vpn.Line{{Local: netip.MustParseAddr(local), Remote: netip.MustParseAddr(remote), Tunnels: 1, Up: 1}}}
	}
	w.said[w.at["core"]].VPN, w.said[w.at["branch"]].VPN = line("10.1.0.1", "10.2.0.1"), line("10.2.0.1", "10.1.0.1")
	r = Remember(w.seen, w.said)
	o = r.Outage([]string{"10.1.0.1"}, nil)
	same(t, "cut off, a tunnel being known", r.cut(o), "branch", "branch-sw", "server")
	if o.Apart != 0 {
		t.Errorf("%d are apart", o.Apart)
	}
}

// Somebody works from the branch: when its router stops, it is all the rest that they
// reach no longer.
func TestWhatIsCutOffIsSeenFromSnmpLens(t *testing.T) {
	w := headAndBranch(true)
	r := Remember(w.seen, w.said)
	from := func(a string) []netip.Addr { return []netip.Addr{netip.MustParseAddr(a)} }
	stopped := []string{"10.2.0.1"}
	same(t, "from nowhere known", r.cut(r.Outage(stopped, nil)), "branch-sw")
	same(t, "from the head office", r.cut(r.Outage(stopped, from("10.1.0.99"))), "branch-sw")
	same(t, "from the branch", r.cut(r.Outage(stopped, from("10.2.0.99"))), "ap1", "ap2", "core", "floor", "server")
	same(t, "from the server itself", r.cut(r.Outage([]string{"10.1.0.1"}, from("10.1.0.20"))), "ap1", "ap2", "branch", "branch-sw", "floor")
}

func TestWhatIsNotKnownIsSaid(t *testing.T) {
	w := headAndBranch(true)
	w.add("10.1.0.30", "printer", "host") // no cable of its is known
	w.seen = append(w.seen, Sighting{Address: "10.1.0.40"})
	r := Remember(w.seen, w.said)
	o := r.Outage([]string{"10.1.0.30", "10.1.0.40", "10.9.9.9"}, nil)
	same(t, "alone", r.names(o.Alone...), "printer")
	same(t, "never read, and never heard of", o.Unknown, "10.1.0.40", "10.9.9.9")
	if o = Remember(nil, nil).Outage([]string{"10.1.0.1"}, nil); len(o.Unknown) != 1 || len(o.Cut)+o.Apart != 0 {
		t.Errorf("with no map at all: %+v", o)
	}
}

// An aggregate goes down with the last of its ports, and not with one of them.
func TestAnAggregateGoesDownWithItsPorts(t *testing.T) {
	w := &wires{}
	w.add("10.0.0.1", "core", "switch")
	w.add("10.0.0.2", "floor", "switch")
	w.add("10.0.0.3", "stack", "switch")
	w.tie("core", 7, "floor", 49)
	w.tie("core", 8, "floor", 50)
	w.tie("core", 9, "stack", 49)
	w.seen[0].Over = map[int][]int{5001: {7, 8}, 5002: {8, 9}, 6001: {5001}}
	r := Remember(w.seen, w.said)
	same(t, "the ports", r.ports(r.Outage([]string{"10.0.0.2"}, nil)), "core 5001", "core 6001", "core 7", "core 8")

	d := Device{Address: "10.0.0.1", Walk: append(walked("1.0.8802.1.1.2.1.4.1.1.9.0.7.1", "floor"),
		gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.31.1.1.1.1.7", Type: gosnmp.OctetString, Value: []byte("Gi7")},
		gosnmp.SnmpPDU{Name: "." + ifStackStatus + ".5001.7", Value: 1}, gosnmp.SnmpPDU{Name: "." + ifStackStatus + ".5001.8", Value: 1},
		gosnmp.SnmpPDU{Name: "." + ifStackStatus + ".0.5001", Value: 1}, gosnmp.SnmpPDU{Name: "." + ifStackStatus + ".5001.0", Value: 1},
		gosnmp.SnmpPDU{Name: "." + ifStackStatus + ".5003.12", Value: 1}, gosnmp.SnmpPDU{Name: "." + ifStackStatus + ".5001.9", Value: 2})}
	if got := See(d).Over; len(got) != 1 || !slices.Equal(got[5001], []int{7, 8}) {
		t.Errorf("read of it: %v", got)
	}
}

// walked is a neighbour heard, as it is read.
func walked(oid, name string) portmap.Walk {
	return portmap.Walk{{Name: "." + oid, Type: gosnmp.OctetString, Value: []byte(name)}}
}

// A device that is a target at two addresses stops at both.
func TestADeviceAskedAtTwoAddresses(t *testing.T) {
	w := headAndBranch(true)
	w.seen[0].Chassis = "00:11:22:33:44:55"
	twin := w.seen[0]
	twin.Address = "10.9.9.1"
	w.seen, w.said = append(w.seen, twin), append(w.said, layers.Said{})
	r := Remember(w.seen, w.said)
	o := r.Outage([]string{"10.1.0.1"}, nil)
	if got := r.Asked[o.Stopped[0]]; len(got) != 2 {
		t.Errorf("it is asked at %q", got)
	}
}

// Two cores every floor goes up to: one after the other, nothing is cut off.
func TestTwoThatCutOnlyTogether(t *testing.T) {
	w := &wires{}
	w.add("10.0.0.1", "core1", "switch")
	w.add("10.0.0.2", "core2", "switch")
	for i := range 3 {
		sw, ap := fmt.Sprint("sw", i), fmt.Sprint("ap", i)
		w.add(fmt.Sprint("10.0.1.", i), sw, "switch")
		w.add(fmt.Sprint("10.0.2.", i), ap, "ap")
		w.tie("core1", i+1, sw, 49)
		w.tie("core2", i+1, sw, 50)
		w.tie(sw, 1, ap, 1)
	}
	r := Remember(w.seen, w.said)
	if o := r.Outage([]string{"10.0.0.1"}, nil); len(o.Cut) != 0 || len(o.Singly) != 0 || len(o.Ports) != 3 {
		t.Errorf("one alone: %+v", o)
	}
	o := r.Outage([]string{"10.0.0.1", "10.0.0.2"}, nil)
	if len(o.Cut) != 2 || len(o.Singly) != 0 {
		t.Errorf("both: %+v", o)
	}
	if o := r.Outage([]string{"10.0.0.1", "10.0.1.0"}, nil); len(o.Cut) != 1 || len(o.Singly) != 1 {
		t.Errorf("one of which cuts alone: %+v", o)
	}
}

// One device alone cuts off what the map says it does, and among several each is counted
// once: cut off, stopped, apart or still there.
func TestAnOutageAgreesWithTheMap(t *testing.T) {
	rnd := rand.New(rand.NewPCG(4, 68))
	for range 300 {
		w := &wires{}
		n := 2 + rnd.IntN(14)
		for i := range n {
			w.add(fmt.Sprint("10.0.0.", i+1), fmt.Sprint("d", i), "switch")
		}
		for k := range rnd.IntN(2 * n) {
			if a, b := rnd.IntN(n), rnd.IntN(n); a != b {
				w.tie(fmt.Sprint("d", a), k+1, fmt.Sprint("d", b), k+1)
			}
		}
		r := Remember(w.seen, w.said)
		c := CutsOf(&r.Graph)
		from := []netip.Addr{netip.MustParseAddr(w.seen[rnd.IntN(n)].Address)}
		for _, p := range r.Weak(from) {
			if is := slices.Concat(r.Stops([]string{p.ID}, from).Cut...); len(is) != p.Cut {
				t.Fatalf("%s: %d among the weak ones, and %q", p.ID, p.Cut, is)
			}
		}
		var some []string
		for _, s := range w.seen {
			if was, is := c.Without(r.Node[s.Address]), slices.Concat(r.Outage([]string{s.Address}, nil).Cut...); len(was) != len(is) {
				t.Fatalf("%s: %q on the map, and %q", s.Name, was, is)
			}
			if rnd.IntN(3) == 0 {
				some = append(some, s.Address)
			}
		}
		o := r.Outage(some, nil)
		all := slices.Concat(append(o.Cut, o.Stopped)...)
		slices.Sort(all)
		if len(slices.Compact(slices.Clone(all))) != len(all) || len(all)+o.Apart > n {
			t.Fatalf("one is counted twice: %+v", o)
		}
	}
}

// What is left may be in parts as large as each other, and where SnmpLens is not known: the one
// that is not cut off is that of the router, and the same whoever answered first.
func TestEqualPartsAreToldApartTheSameWay(t *testing.T) {
	var seen []Sighting
	hub := Sighting{Address: "10.1.0.1", Name: "hub", Kind: "switch"}
	for i, name := range []string{"a", "b", "gate", "c"} {
		s := Sighting{Address: fmt.Sprint("10.1.0.", 10+i), Name: name, Kind: "host"}
		if name == "gate" {
			s.Kind = "router"
		}
		hub.Neighbours = append(hub.Neighbours, Heard{On: fmt.Sprint(i), Neighbour: portmap.Neighbour{Name: name, Kind: s.Kind, Protocol: "lldp"}})
		seen = append(seen, s)
	}
	seen = append(seen, hub)
	for range len(seen) {
		seen = append(seen[1:], seen[0])
		for _, routed := range []bool{true, false} {
			list := slices.Clone(seen)
			want := []string{"a", "b", "c"}
			if !routed {
				want = []string{"b", "c", "gate"}
				for i := range list {
					if list[i].Name == "gate" {
						list[i].Kind = "host"
					}
					if list[i].Name == "hub" {
						list[i].Neighbours = slices.Clone(list[i].Neighbours)
						list[i].Neighbours[2].Neighbour.Kind = "host"
					}
				}
			}
			r := Remember(list, nil)
			o := r.Outage([]string{"10.1.0.1"}, nil)
			same(t, fmt.Sprint("cut off, routed ", routed, ", from ", seen[0].Name), r.cut(o), want...)
			if w := r.Weak(nil); len(w) != 1 || w[0].Cut != 3 {
				t.Errorf("the weak points: %+v", w)
			}
		}
	}
}
