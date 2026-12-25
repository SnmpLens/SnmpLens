package simulator

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/routes"
)

// routeTable is a device's routing table as a manager reads it.
func routeTable(t *testing.T, d Device) *routes.Table {
	t.Helper()
	tr := viewOf(t, d, "")
	s := routes.Sources[1] // ipCidrRouteTable, which every model has
	rows := map[string]*routes.Row{}
	for _, col := range s.Columns {
		root, _ := parseOID(col)
		for e := tr.next(root, nil); e != nil && e.oid.hasPrefix(root); e = tr.next(e.oid, nil) {
			inst := strings.TrimPrefix(e.oid[len(root):].String(), ".")
			if rows[inst] == nil {
				rows[inst] = &routes.Row{Instance: inst, Cells: map[string]gosnmp.SnmpPDU{}}
			}
			rows[inst].Cells[col] = gosnmp.SnmpPDU{Type: gosnmp.Integer, Value: e.val.read(clock{})}
		}
	}
	out := &routes.Table{}
	for _, inst := range slices.Sorted(mapsKeys(rows)) {
		if out.Add(s, []routes.Row{*rows[inst]}) != 1 {
			t.Errorf("%s: %s is no route", d.Name, inst)
		}
	}
	for a := range under(tr, "1.3.6.1.2.1.4.20.1.2") {
		out.AddAddresses([]routes.Row{{Instance: a}})
	}
	return out
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// From any device of a generated network, the routing tables lead to every
// subnet of every site, hop by hop, and out to the provider.
func TestTheSitesOfANetworkReachEachOther(t *testing.T) {
	n := made(t, NetworkSpec{Name: "Campus", Devices: 260, Sites: 12, Seed: 3})
	plan := PlanBench(n.Devices, n.Links)
	tables, owners := map[string]*routes.Table{}, routes.Owners{}
	routers := 0
	for i := range n.Devices {
		d := &n.Devices[i]
		d.Wiring = plan[d.ID]
		tables[d.Name] = routeTable(t, *d)
		owners.Know(d.Name, tables[d.Name].Addresses...)
		if len(d.Wiring.Routes) > 0 {
			routers++
		}
	}
	if routers != 24 {
		t.Errorf("%d devices learnt routes, of a router and a core at each of 12 sites", routers)
	}
	for a, of := range owners {
		// The link to the provider is numbered alike at every site.
		if len(of) > 1 && a.IsPrivate() {
			t.Errorf("%s is an address of %v", a, of)
		}
	}
	follow := func(from string, to netip.Addr) routes.Path {
		return routes.Follow(context.Background(), from, to, func(_ context.Context, device string, to netip.Addr) ([]routes.Route, bool, error) {
			t := tables[device]
			var out []routes.Route
			for _, i := range t.Lookup(to) {
				out = append(out, t.Routes[i])
			}
			return out, len(t.Routes) > 0, nil
		}, func(_ string, a netip.Addr) []string { return owners.Of(a) }, nil, func(routes.Path) {})
	}
	longest := 0
	for i := 0; i < len(n.Devices); i += 7 {
		from := n.Devices[i].Name
		for _, s := range n.Sites {
			for _, subnet := range SiteSubnets(s.Site) {
				p := follow(from, hostIn(subnet.Prefix, 251-12))
				ends := p.Ends()
				if len(ends) != 1 || ends[0].Ways[0].End != routes.Delivered && ends[0].Ways[0].End != routes.Arrives {
					t.Fatalf("%s to %s: %+v", from, subnet.Prefix, p)
				}
				longest = max(longest, len(p.Hops))
			}
		}
		p := follow(from, netip.MustParseAddr("8.8.8.8"))
		if ends := p.Ends(); len(ends) != 1 || ends[0].Ways[0].End != routes.Leaves {
			t.Errorf("%s to the Internet: %+v", from, p)
		}
	}
	if longest < 4 || longest > 6 {
		t.Errorf("the longest path is %s devices", strconv.Itoa(longest))
	}
}
