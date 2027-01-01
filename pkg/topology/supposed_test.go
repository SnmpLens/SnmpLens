package topology

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/portmap"

	"github.com/gosnmp/gosnmp"
)

// bench is a network of switches and hosts by its cables, from which each
// switch learns what a real one would: every device, on the port towards it.
type bench struct {
	ports map[string]map[string]string // device → port → what is at the other end
	hubs  map[string]bool              // no agent: nobody has asked them anything
}

func (b bench) cable(a, aPort, z, zPort string) {
	for _, e := range [][3]string{{a, aPort, z}, {z, zPort, a}} {
		if b.ports[e[0]] == nil {
			b.ports[e[0]] = map[string]string{}
		}
		b.ports[e[0]][e[1]] = e[2]
	}
}

func macOf(device string) string {
	h := 0
	for _, r := range device {
		h = h*31 + int(r)
	}
	return fmt.Sprintf("00:10:%02x:%02x:%02x:%02x", h>>24&255, h>>16&255, h>>8&255, h&255)
}

// behind is every device past one, not going back.
func (b bench) behind(from, back string) []string {
	out := []string{from}
	for _, next := range b.ports[from] {
		if next != back && strings.HasPrefix(from, "sw") || next != back && b.hubs[from] {
			out = append(out, b.behind(next, from)...)
		}
	}
	return out
}

func (b bench) learnt() []Learnt {
	var out []Learnt
	for device, ports := range b.ports {
		if b.hubs[device] {
			continue
		}
		l := Learnt{Address: device, Own: map[string]string{macOf(device): "eth0"}, Ports: map[string][]string{}}
		for port, next := range ports {
			if !strings.HasPrefix(device, "sw") {
				continue
			}
			for _, d := range b.behind(next, device) {
				if !b.hubs[d] {
					l.Ports[port] = append(l.Ports[port], macOf(d))
					l.Stations++
				}
			}
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(x, y Learnt) int { return strings.Compare(x.Address, y.Address) })
	return out
}

func newBench(hubs ...string) bench {
	b := bench{ports: map[string]map[string]string{}, hubs: map[string]bool{}}
	for _, h := range hubs {
		b.hubs[h] = true
	}
	return b
}

// Every switch of a network has learnt every device: each is found on the port
// it is plugged into, and the switches on each other's.
func TestADeviceIsOnTheNearestSwitch(t *testing.T) {
	b := newBench("hub")
	b.cable("sw1", "1", "sw2", "24")
	b.cable("sw2", "23", "sw3", "24")
	b.cable("sw3", "2", "hub", "")
	b.cable("sw1", "7", "ups", "")
	b.cable("sw2", "8", "nas", "")
	b.cable("sw3", "9", "printer", "")
	b.cable("hub", "a", "cam-1", "")
	b.cable("hub", "b", "cam-2", "")
	got := Locate(b.learnt(), Graph{})
	for device, want := range map[string]Behind{
		"ups": {"sw1", "7", "eth0", 0, 0}, "nas": {"sw2", "8", "eth0", 0, 0}, "printer": {"sw3", "9", "eth0", 0, 0},
		// Both on the port, and nobody can tell what is in between.
		"cam-1": {"sw3", "2", "eth0", 1, 0}, "cam-2": {"sw3", "2", "eth0", 1, 0},
		"sw1": {"sw2", "24", "1", 1, 0}, "sw3": {"sw2", "23", "24", 3, 0},
	} {
		if got[device] != want {
			t.Errorf("%s: %+v, not %+v", device, got[device], want)
		}
	}
	// The one in the middle is next to both, and fewer are behind it from here.
	if m := got["sw2"]; (m != Behind{"sw3", "24", "23", 3, 0}) {
		t.Errorf("sw2: %+v", m)
	}
}

func sighted(address, kind string, heard ...Heard) Sighting {
	return Sighting{Address: address, Name: address, Kind: kind, Neighbours: heard}
}

func heard(on, name, port, kind string) Heard {
	return Heard{On: on, Neighbour: portmap.Neighbour{Name: name, Port: port, Kind: kind, Protocol: "lldp"}}
}

func told(g Graph) []string {
	var out []string
	for _, l := range g.Links {
		if l.Supposed {
			out = append(out, fmt.Sprintf("%s %s - %s %s +%d %t", l.A, l.APort, l.B, l.BPort, l.Others, l.Lost))
		}
	}
	return out
}

// A link is supposed where the neighbours leave two parts of the map apart,
// and nowhere else.
func TestLinksAreSupposedWhereNobodyNamesAny(t *testing.T) {
	b := newBench()
	b.cable("sw1", "Gi0/24", "sw2", "Gi0/24")
	b.cable("sw1", "Gi0/7", "ups", "")
	b.cable("sw2", "Gi0/3", "phone", "")
	b.cable("sw2", "Gi0/4", "nas", "")
	seen := []Sighting{
		sighted("sw1", "switch", heard("Gi0/24", "sw2", "GigabitEthernet0/24", "switch")),
		sighted("sw2", "switch", heard("Gi0/24", "sw1", "GigabitEthernet0/24", "switch"), heard("Gi0/3", "phone", "eth0", "phone")),
		sighted("ups", ""), sighted("phone", "phone"), sighted("nas", "host"),
	}
	place := func(b bench) Graph {
		g, _ := Draw(seen)
		for device, at := range Locate(b.learnt(), g) {
			i := slices.IndexFunc(seen, func(s Sighting) bool { return s.Address == device })
			if i >= 0 {
				seen[i].Behind = &at
			}
		}
		g, _ = Draw(seen)
		return g
	}
	if g, _ := Draw(seen); Parts(g) != 3 || len(told(g)) != 0 {
		t.Fatalf("%d parts, and %q before anything was read", Parts(g), told(g))
	}
	g := place(b)
	if got := told(g); !slices.Equal(got, []string{"d:sw1 Gi0/7 - d:ups eth0 +0 false", "d:sw2 Gi0/4 - d:nas eth0 +0 false"}) || Parts(g) != 1 {
		t.Errorf("supposed %q, %d parts", got, Parts(g))
	}

	// A computer plugged into the telephone is behind the telephone.
	pc := newBench()
	pc.cable("sw1", "Gi0/24", "sw2", "Gi0/24")
	pc.cable("sw2", "Gi0/3", "pc", "")
	seen = append(seen[:2:2], sighted("phone", "phone"), sighted("pc", "host"))
	if got := told(place(pc)); !slices.Equal(got, []string{"d:phone  - d:pc eth0 +0 false"}) {
		t.Errorf("behind a telephone: %q", got)
	}
	// Its switch no longer answers, and nobody says so any more.
	seen[1].Silent = true
	if g, _ := Draw(seen); !slices.Equal(told(g), []string{"d:phone  - d:pc eth0 +0 true"}) {
		t.Errorf("behind a switch that is silent: %q", told(g))
	}
}

// A device and what is plugged into it are found by one address: one link
// joins them to the rest.
func TestOneLinkJoinsAPartOfTheMap(t *testing.T) {
	at := func(port string, others int) *Behind { return &Behind{Switch: "sw1", Port: port, Others: others} }
	router, ap := sighted("router", "router", heard("eth1", "ap", "eth0", "ap")), sighted("ap", "ap")
	router.Behind, ap.Behind = at("Gi0/1", 1), at("Gi0/1", 1)
	g, _ := Draw([]Sighting{sighted("sw1", "switch"), router, ap})
	if got := told(g); len(got) != 1 || Parts(g) != 1 {
		t.Errorf("%q, %d parts", got, Parts(g))
	}
	// The switch is not on this map.
	if g, _ := Draw([]Sighting{router, ap}); len(told(g)) != 0 {
		t.Errorf("a switch that is not there: %q", told(g))
	}
}

// An address two devices give is nobody's, and one that is no station's is not
// a device's.
func TestLearnReadsADevicesOwnAddresses(t *testing.T) {
	pdu := func(oid string, v any) gosnmp.SnmpPDU { return gosnmp.SnmpPDU{Name: "." + oid, Value: v} }
	mac := func(b ...byte) []byte { return b }
	walk := portmap.Walk{
		pdu(ifPhysAddress+".1", mac()), pdu(ifPhysAddress+".2", mac(0, 16, 1, 2, 3, 4)), pdu(ifPhysAddress+".3", mac(0, 16, 1, 2, 3, 4)),
		pdu(ifPhysAddress+".4", mac(0, 0, 0, 0, 0, 0)), pdu(ifPhysAddress+".5", mac(1, 0, 94, 0, 0, 1)), pdu(ifPhysAddress+".6", mac(0, 0, 0, 0, 0, 0, 0, 224)),
		pdu(dot1dBridge+".0", mac(0, 16, 1, 2, 3, 9)),
		pdu(ifDescrColumn+".2", []byte("eth0")), pdu(ifDescrColumn+".3", []byte("br0")),
	}
	l := Learn("nas", walk, nil)
	if len(l.Own) != 2 || l.Own["00:10:01:02:03:04"] != "eth0" || l.Stations != 0 {
		t.Errorf("%+v", l)
	}
	sw := Learnt{Address: "sw", Ports: map[string][]string{"1": {"00:10:01:02:03:04"}}, Stations: 1}
	twin := l
	twin.Address = "nas-2"
	if got := Locate([]Learnt{sw, l}, Graph{}); got["nas"].Port != "1" {
		t.Errorf("alone: %+v", got)
	}
	if got := Locate([]Learnt{sw, l, twin}, Graph{}); len(got) != 0 {
		t.Errorf("an address two devices have placed %+v", got)
	}
}

// A campus of a hundred switches, each with every device in its table.
func BenchmarkLocate(b *testing.B) {
	n := newBench()
	for i := range 100 {
		sw := fmt.Sprintf("sw%d", i)
		if i > 0 {
			n.cable(fmt.Sprintf("sw%d", (i-1)/8), fmt.Sprintf("Gi0/%d", 24+i), sw, "Gi0/48")
		}
		for k := range 4 {
			n.cable(sw, fmt.Sprintf("Gi0/%d", k), fmt.Sprintf("host-%d-%d", i, k), "")
		}
	}
	list := n.learnt()
	for b.Loop() {
		if len(Locate(list, Graph{})) != 500 {
			b.Fatal("not every device has a place")
		}
	}
}

// A part is the same whatever the order its links are read in, one device behind the
// other for thousands of them included.
func TestTheLinksOfALongChainMakeOnePart(t *testing.T) {
	const n = 5000
	var links []Link
	for i := range n - 1 {
		links = append(links, Link{A: fmt.Sprint(i), B: fmt.Sprint(i + 1)})
	}
	links = append(links, Link{A: "x", B: "y"})
	back := slices.Clone(links)
	slices.Reverse(back)
	for name, list := range map[string][]Link{"in order": links, "backwards": back} {
		p := joined(list)
		for i := range n {
			if p.root(fmt.Sprint(i)) != p.root("0") {
				t.Fatalf("%s: %d is not with the first", name, i)
			}
		}
		if p.root("x") != p.root("y") || p.root("x") == p.root("0") || p.root("nobody") != "nobody" {
			t.Errorf("%s: %q, %q and %q", name, p.root("x"), p.root("0"), p.root("nobody"))
		}
	}
}
