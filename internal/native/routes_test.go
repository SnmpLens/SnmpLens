package native

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/routes"
)

func aRoute(dest, hop string, kind routes.Kind, proto routes.Proto, metric int) routes.Route {
	r := routes.Route{Key: dest + hop, Dest: netip.MustParsePrefix(dest), Kind: kind, Proto: proto, Metric: metric, Age: 90, Port: "Gi0/1", IfIndex: 1, Active: true}
	if hop != "" {
		r.NextHop = netip.MustParseAddr(hop)
	}
	return r
}

// coreRoutes and edgeRoutes are two devices that route for each other: 10.0.0.1,
// called core, and 10.0.0.5.
func coreRoutes() *routes.Table {
	return &routes.Table{From: []string{"ipCidrRouteTable"}, Addresses: []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("10.20.0.1")},
		Routes: []routes.Route{
			aRoute("0.0.0.0/0", "10.0.0.5", routes.Via, routes.ProtoStatic, 1),
			aRoute("10.0.0.0/24", "", routes.Direct, routes.ProtoLocal, 0),
			aRoute("10.20.0.0/16", "", routes.Direct, routes.ProtoLocal, 0),
			aRoute("192.0.2.0/24", "", routes.Blackhole, routes.ProtoStatic, 0),
		}}
}

func edgeRoutes() *routes.Table {
	gone := aRoute("10.30.0.0/16", "10.0.0.9", routes.Via, 14, -1)
	gone.Active, gone.AS = false, 64512
	return &routes.Table{From: []string{"inetCidrRouteTable"}, Addresses: []netip.Addr{netip.MustParseAddr("10.0.0.5")},
		Routes: []routes.Route{
			aRoute("10.0.0.0/24", "", routes.Direct, routes.ProtoLocal, 0),
			aRoute("10.20.0.0/16", "10.0.0.1", routes.Via, 13, 20),
			gone,
		}}
}

func readRoutes(t *testing.T) (*shell, *routesPage) {
	t.Helper()
	s := openNetwork(t, netRoutes)
	p := &s.u.network.routes
	s.app.routed = func(_ context.Context, device string, said func(int)) (*routes.Table, error) {
		said(3)
		if device == "10.0.0.1" {
			return coreRoutes(), nil
		}
		return edgeRoutes(), nil
	}
	s.wants("Where each device sends what is not for it: its routing table, whole.")
	s.push(&p.run)
	s.settle("the routes", func() bool { return p.left == 0 && p.found.total == 7 })
	s.frame()
	s.frame()
	return s, p
}

// The devices chosen are read side by side, and their routes are one table: a
// next hop is named after the device it is an address of.
func TestTheRoutesOfTheDevicesChosen(t *testing.T) {
	s, p := readRoutes(t)
	if got := s.app.netCalls(); len(got) != 2 || !slices.Contains(got, "routes 10.0.0.1") || !slices.Contains(got, "routes 10.0.0.5") {
		t.Errorf("asked %v", got)
	}
	s.wants("core", "10.20.0.0/16", "on its own network", "0.0.0.0/0", "dropped", "OSPF", "BGP", "64512", "Not in use", "7 routes")
	if first := p.found.rows[0]; first.device != "10.0.0.1" || !slices.Equal(first.via, []string{"10.0.0.5"}) {
		t.Errorf("the default route goes through %v", first.via)
	}

	// One device alone, then all of them again.
	s.push(clickOf(p.chips, "10.0.0.5"))
	s.frame()
	if p.only != "10.0.0.5" || p.found.total != 3 || len(p.found.rows) != 3 {
		t.Errorf("only %q: %d of %d", p.only, len(p.found.rows), p.found.total)
	}
	s.push(&p.again)
	s.settle("the one read again", func() bool { return p.left == 0 })
	if got := s.app.netCalls(); len(got) != 3 || got[2] != "routes 10.0.0.5" {
		t.Errorf("read again: %v", got)
	}
	s.push(clickOf(p.chips, "10.0.0.5"))
	s.frame()

	// By how they came to be there.
	p.origin.Selected = slices.Index(p.origins, 13) + 1
	s.frame()
	if len(p.found.rows) != 1 || p.found.rows[0].Dest.String() != "10.20.0.0/16" {
		t.Errorf("by OSPF: %+v", p.found.rows)
	}
	s.frame()
	s.wants("1 of 7 routes")
}

// An address is looked for on every device: its route on each, whose it is, and
// who has none.
func TestWhereAnAddressGoes(t *testing.T) {
	s, p := readRoutes(t)
	look := func(address string) []string {
		t.Helper()
		p.find.SetText(address)
		s.frame()
		s.frame()
		var out []string
		for _, r := range p.found.rows {
			if r.hit {
				out = append(out, r.device+" "+r.Dest.String())
			}
		}
		return out
	}
	if got := look("10.20.3.4"); !slices.Equal(got, []string{"10.0.0.1 10.20.0.0/16", "10.0.0.5 10.20.0.0/16"}) || len(p.found.rows) != 2 {
		t.Errorf("10.20.3.4: %v among %d", got, len(p.found.rows))
	}
	// A route not in use takes nothing.
	if got := look("10.30.0.1"); !slices.Equal(got, []string{"10.0.0.1 0.0.0.0/0"}) {
		t.Errorf("10.30.0.1: %v", got)
	}
	s.wants("No route to 10.30.0.1 on 10.0.0.5.")
	look("10.20.0.1")
	s.wants("10.20.0.1 is an address of core.")

	// Among all the others.
	s.tick(&p.onlyHits)
	s.frame()
	if got := look("10.20.3.4"); len(got) != 2 || len(p.found.rows) != 7 {
		t.Errorf("among the others: %v of %d", got, len(p.found.rows))
	}
	// What is no address looks for nothing.
	if got := look("10.20"); got != nil || len(p.found.rows) != 7 || p.found.address.IsValid() {
		t.Errorf("no address: %v of %d", got, len(p.found.rows))
	}
}

// What could not be read is said, device by device, and what was read before it
// is kept.
func TestRoutesThatCouldNotBeRead(t *testing.T) {
	s, p := readRoutes(t)
	s.app.routed = func(ctx context.Context, device string, said func(int)) (*routes.Table, error) {
		if device == "10.0.0.1" {
			return &routes.Table{}, errors.New("10.0.0.1: request timeout")
		}
		return &routes.Table{Unread: 2}, nil
	}
	s.push(&p.run)
	s.settle("the second reading", func() bool { return p.left == 0 && p.devices[0].failed != "" })
	s.frame()
	s.wants("core: 10.0.0.1: request timeout", "10.0.0.5: 2 rows could not be read.")
	if p.found.total != 4 {
		t.Errorf("%d routes kept", p.found.total)
	}

	// None at all, which is not a failure.
	s.app.routed = func(context.Context, string, func(int)) (*routes.Table, error) { return &routes.Table{}, nil }
	s.push(&p.run)
	s.settle("no table", func() bool { return p.left == 0 && p.found.total == 0 })
	s.frame()
	s.wants("2 devices give no routing table: core, 10.0.0.5.")

	// Stopped, each is given up at once, with what it had read; one that had
	// not begun is not asked.
	var begun atomic.Int32
	s.app.routed = func(ctx context.Context, device string, said func(int)) (*routes.Table, error) {
		begun.Add(1)
		<-ctx.Done()
		return coreRoutes(), ctx.Err()
	}
	p.devices = nil
	s.frame()
	s.push(&p.run)
	s.settle("both asked", func() bool { return begun.Load() == 2 })
	s.push(&p.run)
	s.settle("stopped", func() bool { return p.left == 0 && p.found.total == 8 })
	s.frame()
	s.wants("core: stopped before the end, some routes are missing.")
}

// The file has what the table shows, in its order, and a cell a device wrote is
// no formula.
func TestTheRoutesAreSaved(t *testing.T) {
	s, p := readRoutes(t)
	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "routes.csv")}
	s.u.files = fd
	p.devices[0].table.Routes[0].Port = "=1+1"
	p.changed++
	p.table.Sort = kit.TableSort{On: true, Col: routeDest, Desc: true}
	s.frame()
	s.frame()
	s.push(&p.csv)
	s.settle("the CSV", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	written, _ := os.ReadFile(fd.path)
	body := string(written)
	lines := strings.Split(body, "\n")
	if len(lines) != 8 || lines[0] != "device,label,destination,type,nextHop,nextHopDevice,interface,ifIndex,origin,metric,age(s),as,active" {
		t.Fatalf("%d lines:\n%s", len(lines), body)
	}
	if !strings.HasPrefix(lines[1], "10.0.0.1,core,192.0.2.0/24,blackhole,") {
		t.Errorf("the first line is %q", lines[1])
	}
	if last := lines[7]; last != "10.0.0.1,core,0.0.0.0/0,via,10.0.0.5,10.0.0.5,'=1+1,1,Static,1,90,,true" {
		t.Errorf("the default route is %q", last)
	}
}

// In Anonymous Mode no address is drawn, but the default route's, which is
// everybody's.
func TestRoutesAreMasked(t *testing.T) {
	s, p := readRoutes(t)
	s.u.anon.on = true
	p.find.SetText("10.20.0.1")
	p.onlyHits.Value = false
	s.frame()
	s.frame()
	drawn := s.drawn()
	for _, secret := range []string{"10.0.0.", "10.20.0.0", "core"} {
		if strings.Contains(drawn, secret) {
			t.Errorf("%q is drawn: %s", secret, drawn)
		}
	}
	s.wants("0.0.0.0/0")
}
