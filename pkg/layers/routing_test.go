package layers

import (
	"net/netip"
	"reflect"
	"testing"
	"time"
)

var ip = netip.MustParseAddr

// OSPF neighbours are of the area of the network they are on, and one a router
// leaves to a third is no fault.
func TestTheSessionsOfARouter(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	r := ReadRouting(walked(ospfRouterID+".0", "10.0.0.1", bgpIdentifier+".0", "10.9.9.9", bgpLocalAS+".0", 65010,
		ospfIfArea+".10.0.0.1.0", "0.0.0.0", ospfIfArea+".10.1.0.1.0", "0.0.0.7", ipNetMask+".10.0.0.1", "255.255.255.0", ipNetMask+".10.1.0.1", "255.255.255.252",
		ospfNbrRouter+".10.0.0.2.0", "10.0.0.2", ospfNbrState+".10.0.0.2.0", 8, ospfNbrRouter+".10.0.0.3.0", "0.0.0.0", ospfNbrState+".10.0.0.3.0", 4,
		ospfNbrState+".10.1.0.2.0", 5, ospfNbrState+".10.7.7.7.0", 1,
		bgpPeerID+".203.0.113.1", "203.0.113.1", bgpPeerState+".203.0.113.1", 6, bgpPeerAdmin+".203.0.113.1", 2, bgpPeerAS+".203.0.113.1", 64500, bgpPeerSince+".203.0.113.1", uint(3600),
		bgpPeerState+".198.51.100.9", 3, bgpPeerAdmin+".198.51.100.9", 2, bgpPeerAS+".198.51.100.9", 64501, bgpPeerError+".198.51.100.9", []byte{4, 0},
		bgpPeerState+".198.51.100.10", 1, bgpPeerAdmin+".198.51.100.10", 1,
		cbgpPeer2State+".1.4.203.0.113.1", 6, cbgpPeer2State+".2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.1", 6, cbgpPeer2AS+".2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.1", 64502,
		eigrpPeerAddr+".0.100.3", []byte{10, 2, 0, 2}), now)
	want := &Routing{Router: "10.0.0.1", AS: 65010, Sessions: []Session{
		{Protocol: OSPF, With: ip("10.0.0.2"), Router: "10.0.0.2", Area: "0.0.0.0", State: "Full"},
		{Protocol: OSPF, With: ip("10.0.0.3"), Area: "0.0.0.0", State: "2-Way", Is: SessionAside},
		{Protocol: OSPF, With: ip("10.1.0.2"), Area: "0.0.0.7", State: "ExStart", Is: SessionForming},
		{Protocol: OSPF, With: ip("10.7.7.7"), State: "Down", Is: SessionDown},
		{Protocol: BGP, With: ip("203.0.113.1"), Router: "203.0.113.1", AS: 64500, State: "Established", Since: now.Add(-time.Hour)},
		{Protocol: BGP, With: ip("198.51.100.9"), AS: 64501, State: "Active", Is: SessionDown, Why: "Hold Timer Expired"},
		{Protocol: BGP, With: ip("198.51.100.10"), State: "Idle", Is: SessionOff},
		{Protocol: BGP, With: ip("2001:db8::1"), AS: 64502, State: "Established"},
		{Protocol: EIGRP, With: ip("10.2.0.2"), AS: 100},
	}}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("%+v", r)
	}

	// OSPF and EIGRP forget one that falls, and BGP does not.
	later := ReadRouting(walked(ospfNbrState+".10.0.0.2.0", 8), now)
	later.Remember(r, now)
	if len(later.Sessions) != 4 || later.Sessions[1].With != ip("10.1.0.2") || later.Sessions[3].Protocol != EIGRP || later.Sessions[3].Is != SessionDown || later.Sessions[3].Gone != now {
		t.Errorf("after: %+v", later.Sessions)
	}
	again := &Routing{}
	again.Remember(later, now.Add(goneKept))
	if len(again.Sessions) != 1 || again.Sessions[0].With != ip("10.0.0.2") {
		t.Errorf("a week later: %+v", again.Sessions)
	}
	if s := (Said{Routing: ReadRouting(walked(bgpLocalAS+".0", 0), now)}); !s.Nothing(Routes) {
		t.Errorf("a device with none: %+v", s.Routing)
	}
}

func TestTheAddressesRoutersShare(t *testing.T) {
	r := ReadRouting(walked(hsrpAddress+".5.10", "10.0.10.1", hsrpPriority+".5.10", uint(110), hsrpState+".5.10", 6, hsrpStandby+".5.10", "0.0.0.0",
		hsrpAddress+".6.20", "10.0.20.1", hsrpState+".6.20", 5, hsrpStandby+".6.20", "10.0.20.3", hsrpAddress+".7.30", "0.0.0.0", hsrpState+".7.30", 1,
		vrrpState+".2.1", 3, vrrpPriority+".2.1", 200, vrrpAddresses+".2.1.192.0.2.1", 1,
		vrrpv3State+".2.1.1", 3, vrrpv3Addresses+".2.1.1.4.192.0.2.1", 1,
		vrrpv3State+".2.9.2", 2, vrrpv3Priority+".2.9.2", 100, vrrpv3Addresses+".2.9.2.16.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.9", 1), time.Time{})
	want := []Shared{
		{Protocol: HSRP, Group: 10, Address: ip("10.0.10.1"), Role: RoleActive, Priority: 110, Alone: true},
		{Protocol: HSRP, Group: 20, Address: ip("10.0.20.1"), Role: RoleStandby},
		{Protocol: VRRP, Group: 1, Address: ip("192.0.2.1"), Role: RoleActive, Priority: 200},
		{Protocol: VRRP, Group: 9, Address: ip("fe80::9"), Role: RoleStandby, Priority: 100},
	}
	if !reflect.DeepEqual(r.Shared, want) {
		t.Errorf("%+v", r.Shared)
	}
}
