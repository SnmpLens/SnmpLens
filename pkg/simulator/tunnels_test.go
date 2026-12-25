package simulator

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/routes"
)

// The sites of a network joined by tunnels: each end gives the other's address,
// one that no other device has, and the routing tables lead through the tunnel
// to a site that nothing else joins, and to no other by it.
func TestTheSitesJoinedByTunnels(t *testing.T) {
	n := made(t, NetworkSpec{Name: "Campus", Devices: 160, Sites: 6, VPN: true, Outages: true, Seed: 4})
	plan := PlanBench(n.Devices, n.Links)
	owners, tables, byName := routes.Owners{}, map[string]*routes.Table{}, map[string]*Device{}
	var hub *Device
	sites := map[int]*Device{} // their routers
	for i := range n.Devices {
		d := &n.Devices[i]
		d.Wiring = plan[d.ID]
		byName[d.Name], tables[d.Name] = d, routeTable(t, *d)
		owners.Know(d.Name, tables[d.Name].Addresses...)
		switch d.Model {
		case "fortigate-60f":
			hub = d
		case "cisco-isr-4331":
			sites[d.Site] = d
		}
	}
	for a, of := range owners {
		if len(of) > 1 {
			t.Errorf("%v is on %v", a, of)
		}
	}
	if hub.VPN != VPNHub || len(hub.Wiring.Tunnels) != 4 {
		t.Fatalf("the head office: %q, %+v", hub.VPN, hub.Wiring.Tunnels)
	}
	cabled := func(d *Device) bool {
		return slices.ContainsFunc(n.Links, func(l Link) bool { return l.A == LinkEnd{d.ID, "Gi0/0/2"} })
	}
	names := map[string]string{} // tunnel to router
	for site, d := range sites {
		// The second site by its tunnel alone, the third by a cable as well, where
		// it is down, the fourth by a cable alone, and so on.
		i := slices.IndexFunc(n.Sites, func(s NetworkSite) bool { return s.Site == site })
		want := []string{"", VPNSite, VPNSite}[i%3]
		if i == 2 {
			want = VPNDown
		}
		if d.VPN != want || cabled(d) != (i%3 != 1) {
			t.Errorf("site %d: VPN %q, cabled %v", i+1, d.VPN, cabled(d))
		}
		if want == "" {
			if len(d.Wiring.Tunnels) != 0 {
				t.Errorf("site %d has tunnels", i+1)
			}
			continue
		}
		here := d.Wiring.Tunnels[0]
		at := slices.IndexFunc(hub.Wiring.Tunnels, func(o BenchTunnel) bool { return o.Seed == here.Seed })
		there := hub.Wiring.Tunnels[at]
		if !slices.Equal(owners.Of(here.Remote), []string{hub.Name}) || !slices.Equal(owners.Of(there.Remote), []string{d.Name}) ||
			here.Local != there.Far || here.Far != there.Local || here.Up != there.Up || here.Up != (want == VPNSite) || here.In != there.Out {
			t.Errorf("site %d: %+v, and %+v", i+1, here, there)
		}
		names[there.Name] = d.Name

		// What a manager reads of it: the MIB of a Cisco lists what is up, and a
		// FortiGate everything.
		mine, up := under(viewOf(t, *d, ""), "1.3.6.1.4.1.9.9.171.1.3.2.1.5"), 0
		if here.Up {
			up = 1
		}
		if len(mine) != up {
			t.Errorf("%s lists %d tunnels", d.Name, len(mine))
		}
	}
	rows := under(viewOf(t, *hub, ""), "1.3.6.1.4.1.12356.101.12.2.2.1.4")
	if len(rows) != 4 {
		t.Errorf("the head office lists %d", len(rows))
	}
	interfaces := 0
	for _, v := range under(viewOf(t, *hub, ""), "1.3.6.1.2.1.2.2.1.2") {
		if s, _ := v.(string); names[s] != "" {
			interfaces++
		}
	}
	if interfaces != 4 {
		t.Errorf("%d of the tunnels are interfaces", interfaces)
	}

	// A tunnel by its interface, or by the networks its keys take.
	tunnels := func(device, port string, to netip.Addr) (string, string) {
		d := byName[device]
		for _, w := range d.Wiring.Tunnels {
			if w.Up && (port == w.Name || port == "" && d != hub && w.Far.Contains(to) && !w.Local.Contains(to)) {
				return owners.Of(w.Remote)[0], w.Name
			}
		}
		return "", ""
	}
	follow := func(from string, to netip.Addr) routes.Path {
		return routes.Follow(context.Background(), from, to, func(_ context.Context, device string, to netip.Addr) ([]routes.Route, bool, error) {
			tab := tables[device]
			var out []routes.Route
			for _, i := range tab.Lookup(to) {
				r := tab.Routes[i]
				for _, w := range byName[device].Wiring.Tunnels {
					if r.IfIndex >= 20 && slices.Index(hub.Wiring.Tunnels, w) == r.IfIndex-20 && byName[device] == hub {
						r.Port = w.Name
					}
				}
				out = append(out, r)
			}
			return out, len(tab.Routes) > 0, nil
		}, func(_ string, a netip.Addr) []string { return owners.Of(a) }, tunnels, func(routes.Path) {})
	}
	crossed := map[string]bool{}
	for _, from := range n.Sites {
		for _, to := range n.Sites {
			if from == to {
				continue
			}
			start := Slug(from.Name, "") + "-core"
			subnet := benchPrefix(to.Site, 10)
			p := follow(start, hostIn(subnet, 250))
			last := p.Ends()[0]
			if last.Ways[0].End != routes.Delivered || !slices.ContainsFunc(tables[last.Device].Addresses, subnet.Contains) {
				t.Errorf("from %s to %s: %+v", from.Name, to.Name, p)
			}
			for _, h := range p.Hops {
				if name := h.Ways[0].Tunnel; name != "" {
					crossed[strings.TrimPrefix(name, "to-")] = true
				}
			}
		}
	}
	alone := map[string]bool{Slug(n.Sites[0].Name, ""): true}
	for i, s := range n.Sites {
		if i%3 == 1 {
			alone[Slug(s.Name, "")] = true
		}
	}
	for name := range crossed {
		if !alone[name] {
			t.Errorf("a path goes through the tunnel to %s, which has a cable", name)
		}
	}
	if len(crossed) != 3 {
		t.Errorf("tunnels gone through: %v", crossed)
	}
}

// The notifications of a router are about the provider its site has.
func TestTheNotificationsOfASite(t *testing.T) {
	d := Device{ID: NewDeviceID(), Name: "rtr", Model: "cisco-isr-4331", Site: 7}
	m, _ := findModel(d.Model)
	tr := viewOf(t, d, "")
	for _, n := range d.notifications(m) {
		for _, name := range n.Objects {
			id, err := parseOID(name)
			if err != nil || tr.notification(id) == nil {
				t.Errorf("%s: nothing at %s", n.Name, name)
			}
		}
	}
	if m.catalogue()[4].Objects[0] != "."+strings.TrimPrefix(m.notifications[2].Objects[0], ".") {
		t.Errorf("the model's own were changed: %+v", m.catalogue()[4])
	}
}
