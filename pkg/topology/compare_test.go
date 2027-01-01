package topology

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// said is an answer in words, each device by its name.
func (b Built) said(w Wanted, r *Remembered) (out []string) {
	name := func(id string) string { return strings.Join(r.names(id), "") }
	for i, d := range b.Devices {
		line := w.Devices[i].ID + " " + d.State
		for _, more := range []struct{ what, is string }{{"at", d.Elsewhere}, {"named", d.Name}, {"kind", d.Kind}} {
			if more.is != "" {
				line += fmt.Sprintf(" %s %s", more.what, more.is)
			}
		}
		out = append(out, line)
	}
	for i, c := range b.Cables {
		line := w.Cables[i].ID + " " + c.State
		if c.State == CableAsDrawn || c.State == CableOtherPorts {
			line += fmt.Sprintf(" %s-%s", c.APort, c.BPort)
		}
		if c.At != "" {
			line += fmt.Sprintf(", %s of %s", c.Port, c.At)
		}
		if c.Leads != "" {
			line += " " + name(c.Leads)
		}
		if len(c.Mute) > 0 {
			line += " for " + strings.Join(c.Mute, " ")
		}
		out = append(out, line)
	}
	for _, i := range b.Extra {
		l := &r.Graph.Links[i]
		ends := []string{name(l.A), name(l.B)}
		slices.Sort(ends)
		out = append(out, "extra "+strings.Join(ends, "-"))
	}
	return out
}

func TestADrawingBesideTheNetwork(t *testing.T) {
	n := headAndBranch(true)
	n.add("10.1.0.3", "spare", "switch")
	n.tie("core", 8, "spare", 1)
	n.tie("floor", 3, "spare", 2)
	r := Remember(n.seen, n.said)
	w := Wanted{
		Devices: []WantedDevice{
			{"d1", "10.1.0.1", "core", "switch"},
			{"d2", "10.1.0.2", "sw-floor", "host"}, // named otherwise, and no computer
			{"d3", "", "AP1.corp.example", "ap"},   // by its name alone
			{"d4", "10.9.9.9", "server", "host"},   // at another address than was written
			{"d5", "10.1.0.99", "sw-new", "switch"},
			{"d6", "", "", "phone"},
			{"d7", "10.2.0.1", "", "firewall"}, // what says it is a router may be one
			{"d8", "10.2.0.2", "branch-sw", "switch"},
			{"d9", "", "ap2", "ap"},
		},
		Cables: []WantedCable{
			{ID: "as drawn", A: "d1", B: "d2", APort: "GigabitEthernet7", BPort: "49"},
			{ID: "no port written", A: "d2", B: "d3"},
			{ID: "other ports", A: "d4", B: "d1", APort: "Gi1", BPort: "Gi21"},
			{ID: "elsewhere", A: "d1", B: "d8", APort: "Gi40"},
			{ID: "no such device", A: "d1", B: "d5"},
			{ID: "missing", A: "d8", B: "d1", APort: "Gi12"},
			{ID: "a second one", A: "d1", B: "d2", APort: "Gi9"},
			{ID: "by radio", A: "d2", B: "d9", APort: "Gi44", Radio: true},
		},
	}
	same(t, "what is there", r.Compare(w).said(w, r),
		"d1 there", "d2 there named floor kind switch", "d3 there", "d4 there at 10.1.0.20", "d5 missing", "d6 unnamed", "d7 there", "d8 there", "d9 there",
		"as drawn asDrawn Gi7-Gi49", "no port written asDrawn Gi1-Gi1", "other ports otherPorts Gi1-Gi20",
		"elsewhere elsewhere, Gi40 of d1 branch", "no such device unknown for d5", "missing missing",
		"a second one through spare", "by radio asDrawn Gi2-Gi1",
		"extra branch-core", "extra branch-branch-sw")
}

// Of two cables between the same devices, the one that is in the wrong port does not take the
// place of the other, whichever was drawn first.
func TestTwoCablesBetweenTheSameDevices(t *testing.T) {
	n := &wires{}
	n.add("10.0.0.1", "a", "switch")
	n.add("10.0.0.2", "b", "switch")
	n.tie("a", 1, "b", 1)
	n.tie("a", 2, "b", 2)
	r := Remember(n.seen, n.said)
	w := Wanted{Devices: []WantedDevice{{"a", "10.0.0.1", "", ""}, {"b", "10.0.0.2", "", ""}}}
	moved, right, free := WantedCable{ID: "moved", A: "b", B: "a", APort: "Gi5", BPort: "Gi1"}, WantedCable{ID: "right", A: "a", B: "b", APort: "Gi1", BPort: "Gi1"}, WantedCable{ID: "free", A: "a", B: "b"}
	for _, c := range []struct {
		cables []WantedCable
		want   []string
	}{
		{[]WantedCable{moved, right}, []string{"moved otherPorts Gi2-Gi2", "right asDrawn Gi1-Gi1"}},
		{[]WantedCable{free, right}, []string{"free asDrawn Gi2-Gi2", "right asDrawn Gi1-Gi1"}},
		{[]WantedCable{moved, free}, []string{"moved otherPorts Gi2-Gi2", "free asDrawn Gi1-Gi1"}},
		{[]WantedCable{right, free, free}, []string{"right asDrawn Gi1-Gi1", "free asDrawn Gi2-Gi2", "free missing"}},
	} {
		w.Cables = c.cables
		same(t, "two cables", r.Compare(w).said(w, r), append([]string{"a there", "b there"}, c.want...)...)
	}
}

// That a device names nobody is no proof that nothing is plugged into it.
func TestACableNobodyCanTellOf(t *testing.T) {
	n := &wires{}
	n.add("10.0.0.1", "a", "switch")
	n.add("10.0.0.2", "b", "switch")
	n.add("10.0.0.3", "server", "host")
	n.tie("a", 1, "b", 1)
	r := Remember(n.seen, n.said)
	w := Wanted{Devices: []WantedDevice{{"a", "10.0.0.1", "", ""}, {"s", "10.0.0.3", "", ""}}, Cables: []WantedCable{
		{ID: "to a server", A: "a", B: "s", APort: "Gi9"}, {ID: "in the other's port", A: "a", B: "s", APort: "Gi1"}}}
	same(t, "a server", r.Compare(w).said(w, r), "a there", "s there", "to a server unknown for s", "in the other's port elsewhere, Gi1 of a b")
	same(t, "nothing read", (&Remembered{}).Compare(w).said(w, &Remembered{}), "a missing", "s missing", "to a server unknown for a s", "in the other's port unknown for a s")
}

func TestThePortThatWasDrawn(t *testing.T) {
	for _, c := range []struct {
		drawn, given string
		want         bool
	}{
		{"Gi1/0/24", "GigabitEthernet1/0/24", true}, {"24", "Gi1/0/24", true}, {"24", "Port 24", true}, {"4", "Gi1/0/24", false},
		{"24", "24", true}, {"024", "ge-0/0/24", true}, {"", "Gi1/0/1", true}, {"Gi1/0/1", "", true}, {"Gi1/0/1", "Gi1/0/2", false}, {"Gi1/0/1", "Te1/0/1", false},
	} {
		if got := samePlug(c.drawn, c.given); got != c.want {
			t.Errorf("%q for %q: %v", c.drawn, c.given, got)
		}
	}
}
