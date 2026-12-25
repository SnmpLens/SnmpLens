package app

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// The routes of three devices, over the wire: one that gives the newest table,
// with its IPv6 networks, one that has only the older one, and the same asked in
// SNMPv1, which says that a table is missing with an error.
func TestTheRoutesOfADevice(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	router := simtest.Start(t, simulator.Device{Model: "cisco-isr-4331", Name: "edge", Versions: []string{"v1", "v2c"}}).Target()
	core := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-9300", Name: "core"}).Target()
	saveSettings(t, l.App, map[string]any{"targets": router + "\n" + core})
	read := func(device string) *routes.Table {
		t.Helper()
		told := 0
		got, err := life.ReadRoutes(context.Background(), device, func(n int) { told = n })
		if err != nil {
			t.Fatal(err)
		}
		if told != len(got.Routes) || got.Unread != 0 || got.More {
			t.Errorf("%s: %d routes, told of %d, %d unread, more %v", device, len(got.Routes), told, got.Unread, got.More)
		}
		for _, r := range got.Routes {
			if r.Port == "" || r.Age < 0 {
				t.Errorf("%s: %+v", device, r)
			}
		}
		return got
	}
	goes := func(got *routes.Table, address string) routes.Route {
		t.Helper()
		at := got.Lookup(netip.MustParseAddr(address))
		if len(at) != 1 {
			t.Fatalf("%s: %d routes take it", address, len(at))
		}
		return got.Routes[at[0]]
	}

	edge := read(router)
	if !slices.Equal(edge.From, []string{"ipCidrRouteTable"}) {
		t.Errorf("the router's come from %v", edge.From)
	}
	if r := goes(edge, "198.18.5.1"); r.Dest.String() != "198.18.0.0/15" || r.Proto.String() != "BGP" || r.AS == 0 || r.Kind != routes.Via || r.Port != "Gi0/0/0" {
		t.Errorf("learnt by BGP: %+v", r)
	}
	if r := goes(edge, "8.8.8.8"); r.Dest.Bits() != 0 || r.Proto != routes.ProtoStatic || !r.NextHop.IsValid() {
		t.Errorf("the default: %+v", r)
	}
	if !edge.Owns(netip.MustParseAddr("10.255.0.1")) || edge.Owns(netip.MustParseAddr("127.0.0.1")) {
		t.Errorf("its addresses: %v", edge.Addresses)
	}

	routed := read(core)
	if !slices.Equal(routed.From, []string{"inetCidrRouteTable"}) {
		t.Errorf("the core's come from %v", routed.From)
	}
	six := slices.IndexFunc(routed.Routes, func(r routes.Route) bool { return r.Dest.Addr().Is6() })
	if six < 0 || routed.Routes[six].Kind != routes.Direct || routed.Routes[six].NextHop.IsValid() {
		t.Errorf("no IPv6 network: %+v", routed.Routes)
	}
	own := routed.Addresses[0]
	if r := goes(routed, own.Next().Next().String()); r.Kind != routes.Direct {
		t.Errorf("on its own network: %+v", r)
	}
	if len(routed.Routes) <= len(edge.Routes) {
		t.Errorf("%d routes on the core", len(routed.Routes))
	}

	saveSettings(t, l.App, map[string]any{"targets": router, "snmpVersion": "v1"})
	if old := read(router); len(old.Routes) != len(edge.Routes) {
		t.Errorf("%d routes in SNMPv1, %d in v2c", len(old.Routes), len(edge.Routes))
	}

	// Given up, it says so and keeps what it read.
	saveSettings(t, l.App, map[string]any{"targets": core})
	ctx, stop := context.WithCancel(context.Background())
	got, err := life.ReadRoutes(ctx, core, func(int) { stop() })
	if err == nil || len(got.Routes) == 0 {
		t.Errorf("given up: %d routes, %v", len(got.Routes), err)
	}
}

// oldRouter is a model that has RFC1213-MIB's routing table and no other: one
// destination to a row, and masks that nest.
func oldRouter(t *testing.T) simulator.CustomModel {
	t.Helper()
	var objects []string
	for _, r := range []struct {
		dest, mask, hop string
		kind            int
	}{{"0.0.0.0", "0.0.0.0", "10.1.0.1", 4}, {"10.0.0.0", "255.0.0.0", "10.1.0.2", 4}, {"10.1.0.0", "255.255.255.0", "10.1.0.9", 3},
		{"10.1.0.128", "255.255.255.128", "10.1.0.3", 4}, {"10.1.0.255", "255.255.255.255", "10.1.0.4", 4}, {"10.2.0.0", "255.255.0.0", "10.1.0.5", 2}} {
		for col, v := range map[int]string{2: "1", 3: "1", 8: strconv.Itoa(r.kind), 9: "3", 10: "60", 1: r.dest, 7: r.hop, 11: r.mask} {
			kind := "Integer32"
			if strings.Contains(v, ".") {
				kind, v = "IpAddress", strconv.Quote(v)
			}
			objects = append(objects, fmt.Sprintf(`{"oid": "1.3.6.1.2.1.4.21.1.%d.%s", "type": %q, "value": %s}`, col, r.dest, kind, v))
		}
	}
	m, err := simulator.ParseCustomModel([]byte(`{"kind": "snmplens-simulator-model", "formatVersion": 1, "id": "old-router", "name": "Old router",
		"category": "network", "system": {"descr": "An old router", "objectId": "1.3.6.1.4.1.32473.1.9"},
		"interfaces": [{"descr": "eth0", "speedMbps": 100, "up": true}], "objects": [` + strings.Join(objects, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := simulator.SetCustomModels([]simulator.CustomModel{m}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = simulator.SetCustomModels(nil) })
	return m
}

// Asked which route takes an address, a device gives the one its whole table
// says, whichever table that is and in any version.
func TestTheRouteToAnAddress(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	ctx := context.Background()
	old := oldRouter(t)
	for _, c := range []struct{ model, version, table string }{
		{"cisco-isr-4331", "v1", "ipCidrRouteTable"},
		{"cisco-isr-4331", "v2c", "ipCidrRouteTable"},
		{"cisco-catalyst-9300", "v2c", "inetCidrRouteTable"},
		{old.ID(), "v1", "ipRouteTable"},
		{old.ID(), "v2c", "ipRouteTable"},
	} {
		device := simtest.Start(t, simulator.Device{Model: c.model, Name: "x", Versions: []string{"v1", "v2c"}}).Target()
		saveSettings(t, l.App, map[string]any{"targets": device, "snmpVersion": c.version})
		whole, err := life.ReadRoutes(ctx, device, func(int) {})
		if err != nil || !slices.Equal(whole.From, []string{c.table}) {
			t.Fatalf("%s: %v, %v", c.model, whole.From, err)
		}
		asked := []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("0.0.0.0"), netip.MustParseAddr("255.255.255.255"), netip.MustParseAddr("2001:db8::1")}
		for _, r := range whole.Routes {
			last := netaddr.LastOf(r.Dest)
			asked = append(asked, r.Dest.Addr(), last)
			if after := last.Next(); after.IsValid() {
				asked = append(asked, after)
			}
		}
		for _, to := range asked {
			var want []routes.Route
			for _, i := range whole.Lookup(to) {
				want = append(want, whole.Routes[i])
			}
			got, given, err := life.RouteTo(ctx, device, to)
			for i := range got {
				if i < len(want) {
					want[i].Age = got[i].Age // it goes on while they are asked
				}
			}
			if err != nil || !slices.Equal(got, want) || given != (to.Is4() || c.table == "inetCidrRouteTable") {
				t.Errorf("%s in %s, %s: %+v, given %v, %v; the table says %+v", c.model, c.version, to, got, given, err, want)
			}
		}
	}
	// One that gives no routing table, and one that does not answer.
	saveSettings(t, l.App, map[string]any{"targets": "127.0.0.1:9", "timeout": 1, "retries": 0})
	if _, _, err := life.RouteTo(ctx, "127.0.0.1:9", netip.MustParseAddr("10.0.0.1")); err == nil {
		t.Error("a device that is not there has said its routes")
	}
}
