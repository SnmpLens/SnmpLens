package topology

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/portmap"
)

// drawnAs is a map in a line: its nodes, then its links, whatever the order they came in.
func drawnAs(seen ...Sighting) string {
	g, _ := Draw(seen)
	var out []string
	for _, n := range g.Nodes {
		out = append(out, n.ID)
	}
	slices.Sort(out)
	var links []string
	for _, l := range g.Links {
		a, b := l.A, l.B
		if a > b {
			a, b = b, a
		}
		if a += "=" + b; l.Both {
			a += " both"
		}
		links = append(links, a)
	}
	slices.Sort(links)
	return strings.Join(out, " ") + " | " + strings.Join(links, ", ")
}

func TestWhichDeviceIsWhich(t *testing.T) {
	const a, b, c = "00:00:00:00:0a:01", "00:00:00:00:0b:01", "00:00:00:00:0c:01"
	hears := func(on, chassis, name, address string) Heard {
		return Heard{On: on, Neighbour: portmap.Neighbour{Chassis: chassis, Name: name, Address: address, Port: "Gi1/0/1", Protocol: "lldp"}}
	}
	walked := func(at int, name, chassis string, heard ...Heard) Sighting {
		return Sighting{Address: fmt.Sprintf("10.0.0.%d", at), Name: name, Chassis: chassis, Neighbours: heard}
	}
	also := func(s Sighting, address string) Sighting { s.Addresses = append(s.Addresses, address); return s }
	for _, x := range []struct {
		what string
		seen []Sighting
		want string
	}{
		{"two switches out of their box, that hear each other",
			[]Sighting{walked(1, "switch", a, hears("Gi1/0/1", b, "switch", "")), walked(2, "switch", b, hears("Gi1/0/1", a, "switch", ""))},
			"d:10.0.0.1 d:10.0.0.2 | d:10.0.0.1=d:10.0.0.2 both"},
		{"and a third that gives no more than their name to whoever hears it",
			[]Sighting{walked(1, "switch", a), walked(2, "switch", b), walked(3, "core", c, hears("Gi1/0/3", "", "switch", ""))},
			"d:10.0.0.1 d:10.0.0.2 d:10.0.0.3 n:switch | d:10.0.0.3=n:switch"},
		{"their name and an address, which says which",
			[]Sighting{walked(1, "switch", a), walked(2, "switch", b), walked(3, "core", c, hears("Gi1/0/3", "", "switch", "10.0.0.2"))},
			"d:10.0.0.1 d:10.0.0.2 d:10.0.0.3 | d:10.0.0.2=d:10.0.0.3"},
		{"one that hears another of its name, which nobody walked",
			[]Sighting{walked(1, "switch", a, hears("Gi1/0/1", b, "switch", ""))},
			"d:10.0.0.1 n:" + b + " | d:10.0.0.1=n:" + b},
		{"one of the name of another, at an address of its own",
			[]Sighting{walked(1, "switch", a), walked(3, "core", c, hears("Gi1/0/3", b, "switch", "10.0.0.2"))},
			"d:10.0.0.1 d:10.0.0.3 n:" + b + " | d:10.0.0.3=n:" + b},
		{"a device that hears itself through a loop",
			[]Sighting{walked(1, "switch", a, hears("Gi1/0/1", a, "switch", ""))},
			"d:10.0.0.1 | "},
		{"a server that gives the address of each of its cards",
			[]Sighting{walked(1, "srv", a), walked(3, "core", c, hears("Gi1/0/3", b, "srv", ""))},
			"d:10.0.0.1 d:10.0.0.3 | d:10.0.0.1=d:10.0.0.3"},
		{"a neighbour that gives its name alone",
			[]Sighting{walked(1, "access", a), walked(3, "core", c, hears("Gi1/0/3", "", "access.example.net", ""))},
			"d:10.0.0.1 d:10.0.0.3 | d:10.0.0.1=d:10.0.0.3"},
		{"two machines that both call themselves by their card",
			[]Sighting{walked(3, "core", c, hears("Gi1/0/3", "vmnic0", "esx-1", ""), hears("Gi1/0/4", "vmnic0", "esx-2", ""), hears("Gi1/0/5", "vmnic1", "esx-1", ""))},
			"d:10.0.0.3 n:esx-2 n:vmnic0 | d:10.0.0.3=n:esx-2, d:10.0.0.3=n:vmnic0, d:10.0.0.3=n:vmnic0"},
		{"one device at two addresses, whose chassis ID was changed in between",
			[]Sighting{also(walked(1, "access", a), "10.0.0.2"), also(walked(2, "access", b), "10.0.0.1"), walked(3, "core", c, hears("Gi1/0/3", "", "access", ""))},
			"d:10.0.0.1 d:10.0.0.3 | d:10.0.0.1=d:10.0.0.3"},
		{"two members of a stack, which give one chassis ID",
			[]Sighting{walked(1, "stack", a), walked(2, "stack", a)},
			"d:10.0.0.1 | "},
	} {
		if got := drawnAs(x.seen...); got != x.want {
			t.Errorf("%s:\n%s, want\n%s", x.what, got, x.want)
		}
		back := slices.Clone(x.seen)
		want := x.want
		if strings.HasPrefix(x.what, "one device at two addresses") || strings.HasPrefix(x.what, "two members") {
			want = strings.ReplaceAll(want, "d:10.0.0.1", "d:10.0.0.2") // by the address asked first
		}
		slices.Reverse(back)
		if got := drawnAs(back...); got != want {
			t.Errorf("%s, the other way round:\n%s, want\n%s", x.what, got, want)
		}
	}
}
