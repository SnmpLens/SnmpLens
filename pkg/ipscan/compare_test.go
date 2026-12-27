package ipscan

import (
	"net/netip"
	"reflect"
	"testing"
	"time"
)

func host(ip, mac string, ports ...int) Host {
	return Host{Addr: netip.MustParseAddr(ip), IP: ip, MAC: mac, Ports: ports}
}

func TestWhatChangedSinceAScan(t *testing.T) {
	was := Keep(time.Now(), []int{22, 80}, []Host{
		host("10.0.0.1", "aa", 22), host("10.0.0.2", "bb", 80), host("10.0.0.3", "cc"), host("10.0.0.4", "dd"), host("10.0.0.9", "", 22),
		// A router that answers for two others.
		host("10.0.0.20", "ff"), host("10.0.0.21", "ff"),
	})
	changes, gone := Compare(was, []int{22, 80, 443}, []Host{
		host("10.0.0.1", "aa", 22, 443), // 443 was not asked before
		host("10.0.0.2", "bb", 22),      // a port for another
		host("10.0.0.3", "ee"),          // another machine
		host("10.0.0.5", "dd"),          // the one that was at .4
		host("10.0.0.6", "gg"),          // a new one
		host("10.0.0.9", "hh", 22),      // nobody knew its MAC
		host("10.0.0.20", "ff"),
	})
	want := map[string]Change{
		"10.0.0.2":  {Opened: []int{22}, Closed: []int{80}},
		"10.0.0.3":  {MAC: "cc"},
		"10.0.0.4":  {Gone: true, To: "10.0.0.5"},
		"10.0.0.5":  {Came: true, From: "10.0.0.4"},
		"10.0.0.6":  {Came: true},
		"10.0.0.21": {Gone: true},
	}
	if !reflect.DeepEqual(changes, want) {
		t.Errorf("got  %+v\nwant %+v", changes, want)
	}
	if len(gone) != 2 || gone[0].IP != "10.0.0.4" || gone[1].IP != "10.0.0.21" || !gone[0].Addr.IsValid() {
		t.Errorf("%+v", gone)
	}
	for r, whole := range map[*Report]bool{{}: true, {Stopped: true}: false, {EchoError: "no"}: false} {
		if r.Whole() != whole {
			t.Errorf("%+v", r)
		}
	}
}

// Two machines that exchanged their addresses are two that moved.
func TestTwoThatChangedPlaces(t *testing.T) {
	changes, gone := Compare(Keep(time.Now(), nil, []Host{host("10.0.0.1", "aa"), host("10.0.0.2", "bb")}), nil, []Host{host("10.0.0.1", "bb"), host("10.0.0.2", "aa")})
	want := map[string]Change{"10.0.0.1": {MAC: "aa", From: "10.0.0.2"}, "10.0.0.2": {MAC: "bb", From: "10.0.0.1"}}
	if !reflect.DeepEqual(changes, want) || gone != nil {
		t.Errorf("%+v %+v", changes, gone)
	}
}
